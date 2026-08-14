// Package redpacket 群红包：高并发争抢同一份有限库存。
//
// 核心问题与电商超卖同源：「检查库存」与「扣减库存」若不原子，
// 并发下会出现超发。设计推演见 docs/01-项目系统架构.md 第四部分。
//
// 双层防护：
//  1. Redis Lua 脚本（性能层）——单线程原子执行判重+出栈+标记，拦截绝大多数并发；
//  2. DB uk_packet_user 唯一键（正确层）——即使 Redis 失效也不可能重复领取。
//
// 不把正确性押在缓存上：两层的失效模式互不相关。
package redpacket

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"miniwechat/server/internal/model"
)

var (
	ErrEmpty        = errors.New("red packet empty")      // 已抢完
	ErrAlreadyGrab  = errors.New("already grabbed")       // 已领取过
	ErrExpired      = errors.New("red packet expired")    // 已过期
	ErrInvalidParam = errors.New("invalid param")         // 参数非法
	ErrNotFound     = errors.New("red packet not found")  //
)

const (
	packetTTL   = 24 * time.Hour      // 红包有效期
	stockTTL    = 25 * time.Hour      // Redis 库存 TTL（略长于有效期，避免边界失效）
	maxCount    = 1000                // 单个红包最大份数
	maxAmount   = int64(20_000_000)   // 单个红包上限 20 万元（分）
)

// grabScript 抢红包原子脚本。
//
// 顺序至关重要：
//   - 判重必须在 RPOP 之前：否则重复用户会先弹出金额再塞回，
//     塞回前的窗口内库存虚假减少，可能导致其他用户误判「已抢完」；
//   - SADD 必须在 RPOP 之后：否则库存已空时用户被错误标记为已领，
//     将永久失去领取机会（即使后续退款回补库存）。
//
// 三步在同一脚本内不可分割，这正是消除 check-then-act 竞态的关键。
var grabScript = redis.NewScript(`
if redis.call('SISMEMBER', KEYS[2], ARGV[1]) == 1 then
    return -2
end
local amount = redis.call('RPOP', KEYS[1])
if not amount then
    return -1
end
redis.call('SADD', KEYS[2], ARGV[1])
return tonumber(amount)
`)

type Service struct {
	db  *gorm.DB
	rdb *redis.Client
}

func NewService(db *gorm.DB, rdb *redis.Client) *Service {
	return &Service{db: db, rdb: rdb}
}

type CreateInput struct {
	ConversationID uint64
	SenderID       uint64
	TotalAmount    int64 // 分
	TotalCount     int
	Blessing       string
}

// Create 发红包：校验 → 预分配金额 → 落库 → 写入 Redis 库存。
//
// 金额拆分放在发红包（低频）而非抢红包（高频万人并发）时执行，
// 使热路径上只剩一次 O(1) 的 RPOP，没有任何计算。
func (s *Service) Create(ctx context.Context, in CreateInput) (*model.RedPacket, []int64, error) {
	if in.TotalCount <= 0 || in.TotalCount > maxCount {
		return nil, nil, ErrInvalidParam
	}
	// 每份至少 1 分，故总额不得小于份数
	if in.TotalAmount < int64(in.TotalCount) || in.TotalAmount > maxAmount {
		return nil, nil, ErrInvalidParam
	}
	if in.Blessing == "" {
		in.Blessing = "恭喜发财，大吉大利"
	}

	amounts := SplitAmount(in.TotalAmount, in.TotalCount)

	rp := model.RedPacket{
		ConversationID: in.ConversationID,
		SenderID:       in.SenderID,
		TotalAmount:    in.TotalAmount,
		TotalCount:     in.TotalCount,
		RemainAmount:   in.TotalAmount,
		RemainCount:    in.TotalCount,
		Blessing:       in.Blessing,
		Status:         model.RedPacketStatusActive,
		ExpiredAt:      time.Now().Add(packetTTL),
	}
	if err := s.db.WithContext(ctx).Create(&rp).Error; err != nil {
		return nil, nil, err
	}

	// 预分配金额入栈（Redis 不可用时降级为纯 DB 模式，见 Grab）
	if s.rdb != nil {
		vals := make([]any, 0, len(amounts))
		for _, a := range amounts {
			vals = append(vals, a)
		}
		pipe := s.rdb.Pipeline()
		pipe.RPush(ctx, stockKey(rp.ID), vals...)
		pipe.Expire(ctx, stockKey(rp.ID), stockTTL)
		pipe.Expire(ctx, gotKey(rp.ID), stockTTL)
		if _, err := pipe.Exec(ctx); err != nil {
			return nil, nil, fmt.Errorf("init stock: %w", err)
		}
	}
	return &rp, amounts, nil
}

// SplitAmount 二倍均值法拆分金额（单位：分）。
//
// 本次金额 = random(1, M/N*2 - 1)，期望锚定在均值 M/N，上界为均值 2 倍：
// 纯随机会让前面的人抽走绝大部分、后面只剩 1 分，方差过大体验差。
//
// 最后一份直接取全部余额，从数学上保证 Σ 各份 ≡ 总额（前 N-1 份的
// 整数舍入残差全部由最后一份兜掉），无需额外补偿逻辑。
func SplitAmount(total int64, count int) []int64 {
	res := make([]int64, 0, count)
	remain := total
	for i := 0; i < count-1; i++ {
		n := int64(count - i) // 剩余份数
		// 上界：均值的 2 倍减 1；当 remain==n（每份恰好 1 分）时上界为 1，
		// 保证后续每人仍能分到 1 分，不会出现分到 0 的情况。
		max := remain/n*2 - 1
		if max < 1 {
			max = 1
		}
		amount := rand.Int63n(max) + 1
		// 防御：必须为后续每份留出至少 1 分
		if remain-amount < n-1 {
			amount = remain - (n - 1)
		}
		res = append(res, amount)
		remain -= amount
	}
	res = append(res, remain) // 最后一份兜掉全部剩余
	return res
}

type GrabResult struct {
	Amount      int64
	IsLuckiest  bool
	RemainCount int
	IsFinished  bool
}

// Grab 抢红包：Redis Lua 原子扣减 → 落库 → 返回结果。
func (s *Service) Grab(ctx context.Context, packetID, userID uint64) (*GrabResult, error) {
	var rp model.RedPacket
	if err := s.db.WithContext(ctx).First(&rp, packetID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if rp.Status == model.RedPacketStatusExpired || time.Now().After(rp.ExpiredAt) {
		return nil, ErrExpired
	}

	// Redis 不可用时降级为 DB 乐观锁（正确但吞吐低，见文档 3.3）
	if s.rdb == nil {
		return s.grabByDB(ctx, &rp, userID)
	}

	res, err := grabScript.Run(ctx, s.rdb,
		[]string{stockKey(packetID), gotKey(packetID)},
		userID,
	).Int64()
	if err != nil {
		// Redis 异常时不允许放行（放行会超发），降级为 DB 乐观锁
		return s.grabByDB(ctx, &rp, userID)
	}

	switch res {
	case -1:
		return nil, ErrEmpty
	case -2:
		return nil, ErrAlreadyGrab
	}
	amount := res

	result, err := s.persist(ctx, &rp, userID, amount)
	if err != nil {
		// 补偿回滚：金额塞回库存 + 移除已领标记。
		// 回滚本身也可能失败（单机架构下的已知局限，见文档 5.2），
		// 残留由过期退款兜底；彻底解决需事务消息 / Saga。
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		s.rdb.RPush(rollbackCtx, stockKey(packetID), amount)
		s.rdb.SRem(rollbackCtx, gotKey(packetID), userID)
		return nil, err
	}
	return result, nil
}

// persist 落库：领取记录 + 主表扣减，同一事务内完成。
func (s *Service) persist(ctx context.Context, rp *model.RedPacket, userID uint64, amount int64) (*GrabResult, error) {
	var remainCount int
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		rec := model.RedPacketRecord{RedPacketID: rp.ID, UserID: userID, Amount: amount}
		if err := tx.Create(&rec).Error; err != nil {
			// 仅唯一键冲突才是「重复领取」（uk_packet_user 兜底防线）；
			// 其他错误（写锁冲突、连接中断等）必须原样返回，否则会把可重试的
			// 系统错误误报成业务拒绝，用户明明该抢到却被告知已领过。
			if isDuplicateKey(err) {
				return ErrAlreadyGrab
			}
			return err
		}
		// 条件更新兼作乐观锁：remain_count > 0 保证不会扣成负数
		upd := tx.Model(&model.RedPacket{}).
			Where("id = ? AND remain_count > 0", rp.ID).
			Updates(map[string]any{
				"remain_count":  gorm.Expr("remain_count - 1"),
				"remain_amount": gorm.Expr("remain_amount - ?", amount),
			})
		if upd.Error != nil {
			return upd.Error
		}
		if upd.RowsAffected == 0 {
			return ErrEmpty
		}
		var fresh model.RedPacket
		if err := tx.Select("remain_count").First(&fresh, rp.ID).Error; err != nil {
			return err
		}
		remainCount = fresh.RemainCount
		if remainCount == 0 {
			return tx.Model(&model.RedPacket{}).Where("id = ?", rp.ID).
				Update("status", model.RedPacketStatusFinished).Error
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &GrabResult{
		Amount:      amount,
		RemainCount: remainCount,
		IsFinished:  remainCount == 0,
		IsLuckiest:  false, // 手气最佳在抢完后由 Detail 计算
	}, nil
}

// isDuplicateKey 判断是否唯一键冲突（跨方言：MySQL 1062 / sqlite UNIQUE constraint）
func isDuplicateKey(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "Duplicate entry") ||
		strings.Contains(msg, "UNIQUE constraint failed") ||
		strings.Contains(msg, "1062")
}

// grabByDB Redis 不可用时的降级路径：DB 乐观锁（CAS）。
// 正确性有保证（WHERE remain_count > 0 使判断与扣减原子），
// 但所有请求争抢同一行，吞吐远低于 Redis 方案。
//
// 对写锁冲突做有限重试：单机 sqlite/MySQL 在高并发下会返回
// SQLITE_BUSY / Lock wait timeout，这类错误是可重试的瞬时冲突，
// 不重试会让本应成功的请求失败（表现为红包没发完）。
func (s *Service) grabByDB(ctx context.Context, rp *model.RedPacket, userID uint64) (*GrabResult, error) {
	const maxRetry = 50
	for i := 0; i < maxRetry; i++ {
		res, err := s.tryGrabByDB(ctx, rp, userID)
		if err == nil {
			return res, nil
		}
		// 业务性错误直接返回，不重试
		if errors.Is(err, ErrEmpty) || errors.Is(err, ErrAlreadyGrab) {
			return nil, err
		}
		if !isRetryable(err) {
			return nil, err
		}
		// 退避后重试，缓解锁竞争
		time.Sleep(time.Duration(rand.Intn(3)+1) * time.Millisecond)
	}
	return nil, errors.New("grab failed after retries")
}

func (s *Service) tryGrabByDB(ctx context.Context, rp *model.RedPacket, userID uint64) (*GrabResult, error) {
	var result *GrabResult
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cur model.RedPacket
		if err := tx.First(&cur, rp.ID).Error; err != nil {
			return err
		}
		if cur.RemainCount <= 0 {
			return ErrEmpty
		}
		// 剩余金额按二倍均值即时拆分；最后一份取全部余额保证守恒
		var amount int64
		if cur.RemainCount == 1 {
			amount = cur.RemainAmount
		} else {
			amount = SplitAmount(cur.RemainAmount, cur.RemainCount)[0]
		}

		rec := model.RedPacketRecord{RedPacketID: rp.ID, UserID: userID, Amount: amount}
		if err := tx.Create(&rec).Error; err != nil {
			if isDuplicateKey(err) {
				return ErrAlreadyGrab
			}
			return err
		}
		upd := tx.Model(&model.RedPacket{}).
			Where("id = ? AND remain_count > 0", rp.ID).
			Updates(map[string]any{
				"remain_count":  gorm.Expr("remain_count - 1"),
				"remain_amount": gorm.Expr("remain_amount - ?", amount),
			})
		if upd.Error != nil {
			return upd.Error
		}
		if upd.RowsAffected == 0 {
			return ErrEmpty
		}
		remain := cur.RemainCount - 1
		if remain == 0 {
			if err := tx.Model(&model.RedPacket{}).Where("id = ?", rp.ID).
				Update("status", model.RedPacketStatusFinished).Error; err != nil {
				return err
			}
		}
		result = &GrabResult{Amount: amount, RemainCount: remain, IsFinished: remain == 0}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// isRetryable 瞬时锁冲突可重试（sqlite BUSY/LOCKED / MySQL 锁等待与死锁）
func isRetryable(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "table is locked") ||
		strings.Contains(msg, "SQLITE_BUSY") ||
		strings.Contains(msg, "SQLITE_LOCKED") ||
		strings.Contains(msg, "Lock wait timeout") ||
		strings.Contains(msg, "Deadlock")
}

type Detail struct {
	ID           uint64   `json:"id"`
	SenderID     uint64   `json:"senderId"`
	TotalAmount  int64    `json:"totalAmount"`
	TotalCount   int      `json:"totalCount"`
	RemainCount  int      `json:"remainCount"`
	Blessing     string   `json:"blessing"`
	Status       int8     `json:"status"`
	MyAmount     int64    `json:"myAmount"`
	Records      []Record `json:"records"`
}

type Record struct {
	UserID     uint64 `json:"userId"`
	Amount     int64  `json:"amount"`
	IsLuckiest bool   `json:"isLuckiest"`
	CreatedAt  string `json:"createdAt"`
}

// Detail 红包详情：领取记录按金额倒序，抢完后标记手气最佳。
func (s *Service) Detail(ctx context.Context, packetID, userID uint64) (*Detail, error) {
	var rp model.RedPacket
	if err := s.db.WithContext(ctx).First(&rp, packetID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	var recs []model.RedPacketRecord
	if err := s.db.WithContext(ctx).
		Where("red_packet_id = ?", packetID).
		Order("amount DESC, id ASC").Find(&recs).Error; err != nil {
		return nil, err
	}

	d := &Detail{
		ID: rp.ID, SenderID: rp.SenderID, TotalAmount: rp.TotalAmount,
		TotalCount: rp.TotalCount, RemainCount: rp.RemainCount,
		Blessing: rp.Blessing, Status: rp.Status,
		Records: make([]Record, 0, len(recs)),
	}
	// 手气最佳仅在抢完后揭晓（未抢完时公布会让后续参与失去意义）
	luckiest := rp.RemainCount == 0 && len(recs) > 0
	for i, r := range recs {
		isLuck := luckiest && i == 0
		if r.UserID == userID {
			d.MyAmount = r.Amount
		}
		d.Records = append(d.Records, Record{
			UserID: r.UserID, Amount: r.Amount, IsLuckiest: isLuck,
			CreatedAt: r.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return d, nil
}

// grabUnsafe 【仅供包内对照单测调用，无 HTTP 入口】
//
// 故意实现为「先查后写」的朴素版本，用于实证竞态确实会导致超发：
//
//	查询 remain_count → 判断 > 0 → 扣减
//
// 检查与扣减之间存在时间窗口，并发下多个请求会读到同一个旧值，
// 各自认为库存充足从而全部扣减成功，最终发出份数超过红包个数。
// 这就是电商超卖的同源问题（docs/01 第四部分）。
//
// 刻意保持为不可导出：原先曾通过 POST /redpacket/:id/grab-unsafe 暴露以做压测
// 对照，该路由已移除（生产环境不应存在故意错误的实现）。对照结论已固化在
// docs/05-压测报告.md 第 4 节，超发行为由 TestGrabUnsafeOversells 持续复现。
func (s *Service) grabUnsafe(ctx context.Context, packetID, userID uint64) (*GrabResult, error) {
	var rp model.RedPacket
	if err := s.db.WithContext(ctx).First(&rp, packetID).Error; err != nil {
		return nil, ErrNotFound
	}

	// ① 查询库存（此刻的值随即可能被其他请求改变）
	var cur model.RedPacket
	if err := s.db.WithContext(ctx).Select("remain_count", "remain_amount").
		First(&cur, packetID).Error; err != nil {
		return nil, err
	}

	// ② 判断——与①之间、与③之间都存在竞态窗口
	if cur.RemainCount <= 0 {
		return nil, ErrEmpty
	}

	amount := cur.RemainAmount / int64(cur.RemainCount)
	if amount < 1 {
		amount = 1
	}

	// ③ 无条件扣减（没有 WHERE remain_count > 0 保护，可扣成负数）
	if err := s.db.WithContext(ctx).Model(&model.RedPacket{}).
		Where("id = ?", packetID).
		Updates(map[string]any{
			"remain_count":  gorm.Expr("remain_count - 1"),
			"remain_amount": gorm.Expr("remain_amount - ?", amount),
		}).Error; err != nil {
		return nil, err
	}

	rec := model.RedPacketRecord{RedPacketID: packetID, UserID: userID, Amount: amount}
	s.db.WithContext(ctx).Create(&rec)

	return &GrabResult{Amount: amount, RemainCount: cur.RemainCount - 1}, nil
}

func stockKey(id uint64) string { return fmt.Sprintf("rp:stock:%d", id) }
func gotKey(id uint64) string   { return fmt.Sprintf("rp:got:%d", id) }

// bindMessage 回填红包关联的消息 ID（红包先落库才能生成 content 中的 id）
func (s *Service) bindMessage(ctx context.Context, packetID, msgID uint64) {
	s.db.WithContext(ctx).Model(&model.RedPacket{}).
		Where("id = ?", packetID).Update("message_id", msgID)
}

// get 查询红包（供广播取会话 ID）
func (s *Service) get(ctx context.Context, packetID uint64) (*model.RedPacket, error) {
	var rp model.RedPacket
	if err := s.db.WithContext(ctx).First(&rp, packetID).Error; err != nil {
		return nil, err
	}
	return &rp, nil
}
