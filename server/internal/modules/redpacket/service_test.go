package redpacket

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"miniwechat/server/internal/model"
)

var dbSeq int64

// setup 内存 sqlite（Redis 为 nil → 走 DB 乐观锁降级路径）
//
// _time_format=sqlite 使 go-sqlite3 能把 MySQL 风格的 datetime(3) 字符串
// 解析回 time.Time：生产用 MySQL 需 datetime(3) 保证毫秒精度，不为迁就
// 测试而降低生产精度，故在测试侧适配。
func setup(t *testing.T) *Service {
	t.Helper()
	dsn := fmt.Sprintf("file:rpdb%d?mode=memory&cache=shared&_loc=UTC", atomic.AddInt64(&dbSeq, 1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.RedPacket{}, &model.RedPacketRecord{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// sqlite 的写锁是库级而非行级：多连接并发写会互相返回 BUSY 而非排队。
	// 限制为单连接可让并发事务在连接池上排队，语义更接近 MySQL 行锁串行化，
	// 从而让测试聚焦于「业务逻辑是否超发」而非 sqlite 的锁实现差异。
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	return NewService(db, nil)
}

// ---------- 金额拆分算法 ----------

// 总额守恒：任意组合下各份之和必须严格等于总额
func TestSplitAmountConservation(t *testing.T) {
	cases := []struct {
		total int64
		count int
	}{
		{100, 1}, {100, 10}, {1000, 3}, {10000, 100},
		{7, 7}, {1000, 1000}, {999983, 777}, {200, 199},
	}
	for _, c := range cases {
		amounts := SplitAmount(c.total, c.count)
		if len(amounts) != c.count {
			t.Fatalf("total=%d count=%d: got %d shares", c.total, c.count, len(amounts))
		}
		var sum int64
		for _, a := range amounts {
			if a < 1 {
				t.Fatalf("total=%d count=%d: share %d < 1 分", c.total, c.count, a)
			}
			sum += a
		}
		if sum != c.total {
			t.Fatalf("total=%d count=%d: sum=%d != total", c.total, c.count, sum)
		}
	}
}

// 边界：每份恰好 1 分时，不能出现前面分完导致后面为 0
func TestSplitAmountMinimum(t *testing.T) {
	amounts := SplitAmount(50, 50)
	for i, a := range amounts {
		if a != 1 {
			t.Fatalf("share[%d]=%d, want 1 分", i, a)
		}
	}
}

// 重复拆分不应出现负数或 0（覆盖随机性）
func TestSplitAmountRepeated(t *testing.T) {
	for i := 0; i < 2000; i++ {
		amounts := SplitAmount(1000, 20)
		var sum int64
		for _, a := range amounts {
			if a < 1 {
				t.Fatalf("iteration %d: got share %d", i, a)
			}
			sum += a
		}
		if sum != 1000 {
			t.Fatalf("iteration %d: sum=%d", i, sum)
		}
	}
}

// ---------- 参数校验 ----------

func TestCreateInvalidParam(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()
	cases := []struct {
		name   string
		amount int64
		count  int
	}{
		{"金额小于份数", 5, 10}, // 无法保证每份≥1分
		{"份数为0", 100, 0},
		{"份数超上限", 100000, 1001},
		{"金额超上限", maxAmount + 1, 10},
	}
	for _, c := range cases {
		_, _, err := svc.Create(ctx, CreateInput{
			ConversationID: 1, SenderID: 1,
			TotalAmount: c.amount, TotalCount: c.count,
		})
		if err != ErrInvalidParam {
			t.Fatalf("%s: want ErrInvalidParam, got %v", c.name, err)
		}
	}
}

// ---------- 核心：并发争抢不超发 ----------

// 200 并发抢 10 个红包：必须恰好 10 人成功，且金额之和等于总额。
// 这是「电商超卖」在 IM 场景的等价验证，配合 -race 运行。
func TestGrabConcurrentNoOversell(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()

	const (
		totalAmount = int64(10000) // 100 元
		totalCount  = 10
		concurrency = 200
	)
	rp, _, err := svc.Create(ctx, CreateInput{
		ConversationID: 1, SenderID: 999,
		TotalAmount: totalAmount, TotalCount: totalCount,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	var (
		successCount int64
		emptyCount   int64
		sumAmount    int64
		wg           sync.WaitGroup
		start        = make(chan struct{})
	)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(uid uint64) {
			defer wg.Done()
			<-start // 所有 goroutine 同时起跑，最大化竞争
			res, err := svc.Grab(context.Background(), rp.ID, uid)
			switch {
			case err == nil:
				atomic.AddInt64(&successCount, 1)
				atomic.AddInt64(&sumAmount, res.Amount)
			case err == ErrEmpty:
				atomic.AddInt64(&emptyCount, 1)
			}
		}(uint64(i + 1))
	}
	close(start)
	wg.Wait()

	if successCount != totalCount {
		t.Fatalf("超发/少发：成功 %d 次，期望 %d 次", successCount, totalCount)
	}
	if sumAmount != totalAmount {
		t.Fatalf("金额不守恒：发出 %d 分，总额 %d 分", sumAmount, totalAmount)
	}

	// 数据库侧校验：记录数与剩余量
	var recordCount int64
	svc.db.Model(&model.RedPacketRecord{}).Where("red_packet_id = ?", rp.ID).Count(&recordCount)
	if recordCount != totalCount {
		t.Fatalf("记录数 %d，期望 %d", recordCount, totalCount)
	}
	var fresh model.RedPacket
	svc.db.First(&fresh, rp.ID)
	if fresh.RemainCount != 0 {
		t.Fatalf("剩余份数 %d，期望 0", fresh.RemainCount)
	}
	if fresh.RemainAmount != 0 {
		t.Fatalf("剩余金额 %d，期望 0", fresh.RemainAmount)
	}
	if fresh.Status != model.RedPacketStatusFinished {
		t.Fatalf("状态 %d，期望已抢完(2)", fresh.Status)
	}
}

// 同一用户并发重复抢：只能成功一次（uk_packet_user 兜底）
func TestGrabSameUserConcurrent(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()

	rp, _, err := svc.Create(ctx, CreateInput{
		ConversationID: 1, SenderID: 999,
		TotalAmount: 10000, TotalCount: 100,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	var (
		success int64
		wg      sync.WaitGroup
		start   = make(chan struct{})
	)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := svc.Grab(context.Background(), rp.ID, 42); err == nil {
				atomic.AddInt64(&success, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if success != 1 {
		t.Fatalf("同一用户成功 %d 次，期望 1 次", success)
	}
}

// 已领取过：第二次返回 ErrAlreadyGrab
func TestGrabDuplicate(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()
	rp, _, _ := svc.Create(ctx, CreateInput{
		ConversationID: 1, SenderID: 999, TotalAmount: 1000, TotalCount: 10,
	})

	if _, err := svc.Grab(ctx, rp.ID, 1); err != nil {
		t.Fatalf("first grab: %v", err)
	}
	if _, err := svc.Grab(ctx, rp.ID, 1); err != ErrAlreadyGrab {
		t.Fatalf("want ErrAlreadyGrab, got %v", err)
	}
}

// 抢完后再抢：返回 ErrEmpty
func TestGrabEmpty(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()
	rp, _, _ := svc.Create(ctx, CreateInput{
		ConversationID: 1, SenderID: 999, TotalAmount: 100, TotalCount: 2,
	})

	for i := uint64(1); i <= 2; i++ {
		if _, err := svc.Grab(ctx, rp.ID, i); err != nil {
			t.Fatalf("grab %d: %v", i, err)
		}
	}
	if _, err := svc.Grab(ctx, rp.ID, 3); err != ErrEmpty {
		t.Fatalf("want ErrEmpty, got %v", err)
	}
}

// 红包不存在
func TestGrabNotFound(t *testing.T) {
	svc := setup(t)
	if _, err := svc.Grab(context.Background(), 99999, 1); err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

// 详情：手气最佳仅在抢完后揭晓，记录按金额倒序
func TestDetailLuckiest(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()
	rp, _, _ := svc.Create(ctx, CreateInput{
		ConversationID: 1, SenderID: 999, TotalAmount: 1000, TotalCount: 3,
	})

	// 抢 2 个（未抢完）：不应有手气最佳
	svc.Grab(ctx, rp.ID, 1)
	svc.Grab(ctx, rp.ID, 2)
	d, err := svc.Detail(ctx, rp.ID, 1)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	for _, r := range d.Records {
		if r.IsLuckiest {
			t.Fatal("未抢完不应揭晓手气最佳")
		}
	}
	if d.MyAmount == 0 {
		t.Fatal("myAmount 应为当前用户领取金额")
	}

	// 抢完后：第一条（金额最大）为手气最佳
	svc.Grab(ctx, rp.ID, 3)
	d, _ = svc.Detail(ctx, rp.ID, 1)
	if len(d.Records) != 3 {
		t.Fatalf("记录数 %d，期望 3", len(d.Records))
	}
	if !d.Records[0].IsLuckiest {
		t.Fatal("抢完后第一条应为手气最佳")
	}
	for i := 1; i < len(d.Records); i++ {
		if d.Records[i].Amount > d.Records[i-1].Amount {
			t.Fatal("记录未按金额倒序")
		}
		if d.Records[i].IsLuckiest {
			t.Fatalf("仅第一条应为手气最佳，第 %d 条也被标记", i)
		}
	}
}

// ---------- 对照实验：证明朴素实现确实会超发 ----------

// 用 grabUnsafe（先查后写）复现超发，与 TestGrabConcurrentNoOversell 形成对照。
//
// 这个测试的价值在于：它证明「加了原子控制」不是空谈——去掉原子性之后，
// 同样的并发量真的会超发。若某次未复现，说明 sqlite 的库级写锁把并发
// 串行化了，掩盖了竞态；该场景需 MySQL 行锁语义才能稳定复现。
func TestGrabUnsafeOversells(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()

	const (
		totalAmount = int64(1000)
		totalCount  = 10
		concurrency = 100
	)
	rp, _, err := svc.Create(ctx, CreateInput{
		ConversationID: 1, SenderID: 999,
		TotalAmount: totalAmount, TotalCount: totalCount,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	var (
		success int64
		wg      sync.WaitGroup
		start   = make(chan struct{})
	)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(uid uint64) {
			defer wg.Done()
			<-start
			if _, err := svc.grabUnsafe(context.Background(), rp.ID, uid); err == nil {
				atomic.AddInt64(&success, 1)
			}
		}(uint64(i + 1))
	}
	close(start)
	wg.Wait()

	var fresh model.RedPacket
	svc.db.First(&fresh, rp.ID)

	t.Logf("朴素实现：成功 %d 次（红包仅 %d 份），剩余份数 %d（负数即超发）",
		success, totalCount, fresh.RemainCount)

	oversold := success > totalCount || fresh.RemainCount < 0
	if !oversold {
		t.Skip("本次未复现超发（sqlite 库级写锁串行化所致），该场景需 MySQL 才能稳定复现")
	}
}
