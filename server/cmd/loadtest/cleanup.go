// cleanup.go 压测数据清理。
//
// 为什么必须清理：压测会按 -users 规模造出成百上千个账号、群、会话成员与红包记录，
// 若不清理，这些数据会污染真实环境（会话列表被压测群塞满、用户搜索命中 lt* 账号），
// 且下一轮压测的正确性校验容易被残留数据干扰。
//
// 为什么直连数据库而不是调接口：
//   - 服务端**没有也不应该有**「删除用户」这类接口，为压测便利去开一个破坏性接口
//     等于在生产代码里留后门（同 limitCleaner 不改鉴权代码的取舍一致）；
//   - 清理需要跨 7 张表按前缀批量删除，接口逐个调用既慢又无法保证原子性。
//
// 安全边界：删除范围一律由「用户名前缀」严格限定，前缀为空则直接拒绝执行，
// 绝不出现无 WHERE 条件的 DELETE。
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	"gorm.io/gorm/schema"

	"miniwechat/server/internal/config"
	"miniwechat/server/internal/model"
)

// cleaner 压测数据清理器，持有独立的 DB/Redis 连接（不与压测请求共享）
type cleaner struct {
	db  *gorm.DB
	rdb *redis.Client
}

// newCleaner 建立清理所需连接；任一失败返回 nil，调用方跳过清理而非中断压测
func newCleaner() *cleaner {
	cfg := config.MustLoad()

	db, err := gorm.Open(mysql.Open(cfg.MySQL.DSN()), &gorm.Config{
		NamingStrategy: schema.NamingStrategy{SingularTable: true},
		Logger:         gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		fmt.Printf("  (MySQL 不可达，跳过数据清理: %v)\n", err)
		return nil
	}

	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		// Redis 不可达不阻止 DB 清理，只是缓存键留待自然过期
		fmt.Printf("  (Redis 不可达，仅清理数据库: %v)\n", err)
		rdb.Close()
		rdb = nil
	}
	return &cleaner{db: db, rdb: rdb}
}

func (c *cleaner) close() {
	if c == nil {
		return
	}
	if sqlDB, err := c.db.DB(); err == nil {
		sqlDB.Close()
	}
	if c.rdb != nil {
		c.rdb.Close()
	}
}

// cleanupStat 各表删除行数，用于打印可核对的清理报告
type cleanupStat struct {
	users        int64
	groups       int64
	groupMembers int64
	convs        int64
	convMembers  int64
	messages     int64
	packets      int64
	packetRecs   int64
	sessions     int64
	redisKeys    int64
}

// run 按用户名前缀清理该轮压测产生的全部数据。
//
// 删除顺序遵循「先子表后主表」，避免中途失败时留下无主的关联行：
// 消息/红包记录 → 红包 → 会话成员 → 会话 → 群成员 → 群 → 会话凭据 → 用户。
func (c *cleaner) run(prefix string) (*cleanupStat, error) {
	if c == nil {
		return nil, nil
	}
	if prefix == "" {
		// 防御性检查：没有前缀就等于全表删除，必须拒绝
		return nil, fmt.Errorf("拒绝执行：前缀为空会导致全表删除")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	db := c.db.WithContext(ctx)

	// 1. 定位本轮压测账号（唯一的身份锚点，后续全部按这批 ID 展开）
	//
	// 匹配 "prefix_序号"（压测批量账号）与 "prefix" 本身（手工造的单个账号）。
	// LIKE 中 _ 是单字符通配，必须转义为 \_，否则 lt123_ 会误匹配 lt1234。
	var userIDs []uint64
	if err := db.Model(&model.User{}).
		Where("username = ? OR username LIKE ?", prefix, prefix+"\\_%").
		Pluck("id", &userIDs).Error; err != nil {
		return nil, fmt.Errorf("查询压测账号: %w", err)
	}
	if len(userIDs) == 0 {
		return &cleanupStat{}, nil
	}

	st := &cleanupStat{}

	// 2. 由账号反查其创建的群与参与的会话
	var groupIDs []uint64
	db.Model(&model.ChatGroup{}).Where("owner_id IN ?", userIDs).Pluck("id", &groupIDs)

	var convIDs []uint64
	db.Model(&model.ConversationMember{}).
		Where("user_id IN ?", userIDs).
		Distinct().Pluck("conversation_id", &convIDs)
	// 群会话可能因成员已被清空而漏掉，按 group_id 再补一次
	if len(groupIDs) > 0 {
		var groupConvIDs []uint64
		db.Model(&model.Conversation{}).Where("group_id IN ?", groupIDs).Pluck("id", &groupConvIDs)
		convIDs = mergeUnique(convIDs, groupConvIDs)
	}

	// 3. 子表：红包记录 → 红包 → 消息
	if len(convIDs) > 0 {
		var packetIDs []uint64
		db.Model(&model.RedPacket{}).Where("conversation_id IN ?", convIDs).Pluck("id", &packetIDs)
		if len(packetIDs) > 0 {
			st.packetRecs = deleteIn(db, &model.RedPacketRecord{}, "red_packet_id IN ?", packetIDs)
			st.packets = deleteIn(db, &model.RedPacket{}, "id IN ?", packetIDs)
			if c.rdb != nil {
				st.redisKeys += c.delRedPacketKeys(ctx, packetIDs)
			}
		}
		st.messages = deleteIn(db, &model.Message{}, "conversation_id IN ?", convIDs)
		st.convMembers = deleteIn(db, &model.ConversationMember{}, "conversation_id IN ?", convIDs)
		st.convs = deleteIn(db, &model.Conversation{}, "id IN ?", convIDs)
		if c.rdb != nil {
			st.redisKeys += c.delConvKeys(ctx, convIDs)
		}
	}

	// 4. 群与群成员
	if len(groupIDs) > 0 {
		st.groupMembers = deleteIn(db, &model.GroupMember{}, "group_id IN ?", groupIDs)
		st.groups = deleteIn(db, &model.ChatGroup{}, "id IN ?", groupIDs)
	}
	// 压测账号即使不是群主也可能残留成员行
	st.groupMembers += deleteIn(db, &model.GroupMember{}, "user_id IN ?", userIDs)

	// 5. 账号相关：登录凭据、好友关系与申请、用户本体
	st.sessions = deleteIn(db, &model.LoginSession{}, "user_id IN ?", userIDs)
	deleteIn(db, &model.FriendRelation{}, "user_id IN ? OR friend_id IN ?", userIDs, userIDs)
	deleteIn(db, &model.FriendRequest{}, "from_user_id IN ? OR to_user_id IN ?", userIDs, userIDs)
	st.users = deleteIn(db, &model.User{}, "id IN ?", userIDs)

	// 6. Redis 上的会话 seq / 限流 / 在线状态残留
	if c.rdb != nil {
		st.redisKeys += c.delUserKeys(ctx, userIDs)
		st.redisKeys += c.delKeysByPattern(ctx, "ratelimit:login:*")
	}
	return st, nil
}

// deleteIn 分批执行 DELETE，避免 IN 列表过长触发 SQL 长度限制或长事务锁表
func deleteIn(db *gorm.DB, dest any, cond string, args ...any) int64 {
	const batch = 500
	// 仅第一个参数是 ID 切片时才分批；多参数条件（如 OR 双列）直接整体执行
	ids, ok := args[0].([]uint64)
	if !ok || len(args) != 1 {
		res := db.Where(cond, args...).Delete(dest)
		return res.RowsAffected
	}

	var total int64
	for i := 0; i < len(ids); i += batch {
		end := i + batch
		if end > len(ids) {
			end = len(ids)
		}
		res := db.Where(cond, ids[i:end]).Delete(dest)
		total += res.RowsAffected
	}
	return total
}

func (c *cleaner) delRedPacketKeys(ctx context.Context, packetIDs []uint64) int64 {
	// 键名与 redpacket/service.go 的 stockKey/gotKey 保持一致
	keys := make([]string, 0, len(packetIDs)*2)
	for _, id := range packetIDs {
		keys = append(keys,
			fmt.Sprintf("rp:stock:%d", id),
			fmt.Sprintf("rp:got:%d", id))
	}
	return c.del(ctx, keys)
}

func (c *cleaner) delConvKeys(ctx context.Context, convIDs []uint64) int64 {
	keys := make([]string, 0, len(convIDs)*3)
	for _, id := range convIDs {
		keys = append(keys,
			fmt.Sprintf("conv:seq:%d", id),
			fmt.Sprintf("conv:members:%d", id),
			fmt.Sprintf("msg:hot:%d", id))
	}
	return c.del(ctx, keys)
}

func (c *cleaner) delUserKeys(ctx context.Context, userIDs []uint64) int64 {
	// 键名与 gateway/handler.go 的 onlineKey 保持一致
	keys := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		keys = append(keys, fmt.Sprintf("ws:online:%d", id))
	}
	return c.del(ctx, keys)
}

// del 精确删除已知键名，不用 KEYS 扫描（大 key 空间下 KEYS 会阻塞 Redis）
func (c *cleaner) del(ctx context.Context, keys []string) int64 {
	const batch = 500
	var total int64
	for i := 0; i < len(keys); i += batch {
		end := i + batch
		if end > len(keys) {
			end = len(keys)
		}
		n, err := c.rdb.Del(ctx, keys[i:end]...).Result()
		if err == nil {
			total += n
		}
	}
	return total
}

// delKeysByPattern 仅用于键数量可控的限流键；用 SCAN 而非 KEYS 避免阻塞
func (c *cleaner) delKeysByPattern(ctx context.Context, pattern string) int64 {
	var (
		cursor uint64
		total  int64
	)
	for {
		keys, next, err := c.rdb.Scan(ctx, cursor, pattern, 500).Result()
		if err != nil {
			return total
		}
		if len(keys) > 0 {
			total += c.del(ctx, keys)
		}
		if next == 0 {
			return total
		}
		cursor = next
	}
}

func mergeUnique(a, b []uint64) []uint64 {
	seen := make(map[uint64]struct{}, len(a)+len(b))
	out := make([]uint64, 0, len(a)+len(b))
	for _, list := range [][]uint64{a, b} {
		for _, v := range list {
			if _, ok := seen[v]; ok {
				continue
			}
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

func (st *cleanupStat) print() {
	if st == nil {
		return
	}
	fmt.Println("------- 数据清理结果 -------")
	fmt.Printf("用户        : %d\n", st.users)
	fmt.Printf("登录凭据    : %d\n", st.sessions)
	fmt.Printf("群 / 群成员 : %d / %d\n", st.groups, st.groupMembers)
	fmt.Printf("会话 / 成员 : %d / %d\n", st.convs, st.convMembers)
	fmt.Printf("消息        : %d\n", st.messages)
	fmt.Printf("红包 / 记录 : %d / %d\n", st.packets, st.packetRecs)
	fmt.Printf("Redis 键    : %d\n", st.redisKeys)
}
