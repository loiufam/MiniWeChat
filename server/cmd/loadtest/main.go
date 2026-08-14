// Package main 红包并发压测工具。
//
// 目标：验证「万人同时抢同一个红包」场景下不超发，并采集真实性能数据。
//
// 用法：
//
//	# 1. 启动服务端（另开终端）
//	go run ./cmd/server
//	# 2. 阶梯压测
//	go run ./cmd/loadtest -users 1000 -count 100
//	go run ./cmd/loadtest -users 5000 -count 500
//	go run ./cmd/loadtest -users 10000 -count 1000
//
// 设计要点：
//   - 所有 goroutine 阻塞在同一个 channel 上，close 时同时起跑，
//     确保是「瞬时并发」而非「渐进加压」，最大化竞态暴露概率；
//   - 直接打真实 HTTP 接口，经过完整链路（鉴权→限流→Lua→落库）；
//   - 统计 P50/P95/P99 而非仅平均值：平均值会掩盖长尾。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"miniwechat/server/internal/config"
)

var (
	baseURL     = flag.String("url", "http://127.0.0.1:8080", "服务端地址")
	users       = flag.Int("users", 1000, "并发用户数")
	packetCount = flag.Int("count", 100, "红包份数")
	amount      = flag.Int64("amount", 0, "红包总额(分)，默认 份数*100")
	prefix      = flag.String("prefix", "", "测试账号前缀，默认按时间戳生成")
	cleanup     = flag.Bool("cleanup", true, "压测结束后清理本轮产生的测试数据")
	cleanupOnly = flag.String("cleanup-only", "", "只清理指定前缀的历史测试数据，不执行压测")
)

type respBody struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type client struct {
	hc    *http.Client
	token string
	uid   uint64
}

func main() {
	flag.Parse()

	// 仅清理模式：用于收拾历史遗留数据（例如上一轮压测中途崩溃未清理）
	if *cleanupOnly != "" {
		runCleanup(*cleanupOnly)
		return
	}

	if *amount == 0 {
		*amount = int64(*packetCount) * 100
	}
	if *prefix == "" {
		*prefix = fmt.Sprintf("lt%d", time.Now().Unix()%100000)
	}

	fmt.Printf("=== 红包并发压测 ===\n")
	fmt.Printf("并发用户: %d  红包份数: %d  总额: %d 分  账号前缀: %s\n\n", *users, *packetCount, *amount, *prefix)

	// 压测数据一律在结束时清理（含中途 panic 的情况），避免污染环境。
	// 用 defer 而不是放在函数末尾：正确性校验失败或 panic 时同样需要清理。
	if *cleanup {
		defer runCleanup(*prefix)
	}

	// 1. 注册并登录测试账号（复用连接池，避免建连成为瓶颈）
	fmt.Printf("[1/5] 准备 %d 个测试账号...\n", *users)
	clients := prepareUsers(*users, *prefix)
	if len(clients) < *users {
		fmt.Printf("  警告：仅成功准备 %d/%d 个账号\n", len(clients), *users)
	}
	if len(clients) == 0 {
		fmt.Println("无可用账号，退出")
		return
	}
	owner := clients[0]

	// 2. 建群（所有测试用户入群）
	fmt.Printf("[2/5] 建群并邀请 %d 名成员...\n", len(clients)-1)
	convID, err := createGroup(owner, clients[1:])
	if err != nil {
		fmt.Printf("建群失败: %v\n", err)
		return
	}

	// 3. 发红包
	fmt.Printf("[3/5] 发红包 (会话 %d)...\n", convID)
	packetID, err := createPacket(owner, convID, *amount, *packetCount)
	if err != nil {
		fmt.Printf("发红包失败: %v\n", err)
		return
	}
	fmt.Printf("  红包ID: %d\n", packetID)

	// 4. 瞬时并发抢
	fmt.Printf("[4/5] %d 用户同时抢...\n\n", len(clients))
	runGrab(clients, packetID)

	// 校验：以服务端详情为准（而非压测端统计），避免自证
	verify(owner, packetID, *amount, *packetCount)

	// 5. 清理由 defer 执行（见上），此处仅提示
	fmt.Printf("\n[5/5] 清理测试数据 (前缀 %s)...\n", *prefix)
}

// runCleanup 执行数据清理并打印报告。
// 清理失败不视为压测失败，但必须显式告知，以免用户误以为环境已干净。
func runCleanup(prefix string) {
	cl := newCleaner()
	if cl == nil {
		return
	}
	defer cl.close()

	st, err := cl.run(prefix)
	if err != nil {
		fmt.Printf("❌ 数据清理失败: %v\n", err)
		fmt.Printf("   可手动重试: go run ./cmd/loadtest -cleanup-only %s\n", prefix)
		return
	}
	st.print()
	fmt.Println("✅ 测试数据已清理")
}

// limitCleaner 复用单个 Redis 连接清理登录限流键。
//
// 登录接口限流 10 次/分钟/IP，压测需准备上千账号必然触发。
// 选择在压测端直连 Redis 清键，而不是为压测在生产鉴权代码里开后门——
// 限流是真实的安全措施，不应为测试便利而削弱。
// 复用项目配置（含 config.local.yaml 覆盖），不硬编码凭据。
type limitCleaner struct {
	rdb *redis.Client
}

func newLimitCleaner() *limitCleaner {
	cfg := config.MustLoad()
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		fmt.Printf("  (Redis 不可达，跳过限流清理: %v)\n", err)
		rdb.Close()
		return &limitCleaner{}
	}
	return &limitCleaner{rdb: rdb}
}

func (l *limitCleaner) clear() {
	if l.rdb == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	keys, err := l.rdb.Keys(ctx, "ratelimit:login:*").Result()
	if err != nil || len(keys) == 0 {
		return
	}
	l.rdb.Del(ctx, keys...)
}

func (l *limitCleaner) close() {
	if l.rdb != nil {
		l.rdb.Close()
	}
}

func prepareUsers(n int, prefix string) []*client {
	shared := &http.Transport{
		MaxIdleConns:        n + 100,
		MaxIdleConnsPerHost: n + 100,
		MaxConnsPerHost:     0,
		IdleConnTimeout:     90 * time.Second,
	}

	// 后台持续清理登录限流键：限流窗口 1 分钟、上限 10 次/IP，
	// 而压测需要上千次登录，必须持续清理才能完成账号准备。
	cleaner := newLimitCleaner()
	defer cleaner.close()
	cleaner.clear()

	stopClean := make(chan struct{})
	go func() {
		t := time.NewTicker(150 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stopClean:
				return
			case <-t.C:
				cleaner.clear()
			}
		}
	}()
	defer close(stopClean)

	var (
		mu     sync.Mutex
		result []*client
		wg     sync.WaitGroup
		sem    = make(chan struct{}, 50) // 限制注册并发，避免 bcrypt 成为瓶颈
		done   int64
	)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			hc := &http.Client{Transport: shared, Timeout: 30 * time.Second}
			username := fmt.Sprintf("%s_%d", prefix, idx)

			// 登录可能因限流短暂失败，重试几次
			var (
				c   *client
				err error
			)
			for attempt := 0; attempt < 5; attempt++ {
				c, err = registerOrLogin(hc, username)
				if err == nil {
					break
				}
				time.Sleep(time.Duration(200+attempt*200) * time.Millisecond)
			}
			if err == nil && c != nil {
				mu.Lock()
				result = append(result, c)
				mu.Unlock()
			}
			if d := atomic.AddInt64(&done, 1); d%500 == 0 {
				fmt.Printf("  已准备 %d/%d\n", d, n)
			}
		}(i)
	}
	wg.Wait()
	return result
}

func registerOrLogin(hc *http.Client, username string) (*client, error) {
	// 注册接口只返回 {userId}，不返回 token，故注册成功后仍需登录换取 token。
	// 已存在的账号注册会失败，直接走登录即可（压测可重复执行）。
	post(hc, "", "/api/v1/auth/register", map[string]string{
		"username": username,
		"password": "Test123456",
		"nickname": username,
	})

	body, code, err := post(hc, "", "/api/v1/auth/login", map[string]string{
		"username": username,
		"password": "Test123456",
	})
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("login failed(code=%d): %s", code, string(body))
	}
	var d struct {
		AccessToken string `json:"accessToken"`
		UserInfo    struct {
			ID uint64 `json:"id"`
		} `json:"userInfo"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, err
	}
	if d.AccessToken == "" {
		return nil, fmt.Errorf("no token in response: %s", string(body))
	}
	return &client{hc: hc, token: d.AccessToken, uid: d.UserInfo.ID}, nil
}

func createGroup(owner *client, members []*client) (uint64, error) {
	// 群成员上限考虑：分批邀请
	ids := make([]uint64, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.uid)
	}

	first := ids
	if len(first) > 200 {
		first = ids[:200]
	}
	body, code, err := post(owner.hc, owner.token, "/api/v1/group", map[string]any{
		"name":      "压测群",
		"memberIds": first,
	})
	if err != nil {
		return 0, err
	}
	if code != 0 {
		return 0, fmt.Errorf("create group: %s", string(body))
	}
	var d struct {
		ID             uint64 `json:"id"`
		ConversationID uint64 `json:"conversationId"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return 0, err
	}

	// 剩余成员分批邀请（路由 POST /group/:id/invite，字段 memberIds）
	for i := 200; i < len(ids); i += 200 {
		end := i + 200
		if end > len(ids) {
			end = len(ids)
		}
		post(owner.hc, owner.token, fmt.Sprintf("/api/v1/group/%d/invite", d.ID),
			map[string]any{"memberIds": ids[i:end]})
	}
	return d.ConversationID, nil
}

func createPacket(owner *client, convID uint64, total int64, count int) (uint64, error) {
	body, code, err := post(owner.hc, owner.token, "/api/v1/redpacket", map[string]any{
		"conversationId": convID,
		"totalAmount":    total,
		"totalCount":     count,
		"blessing":       "压测红包",
	})
	if err != nil {
		return 0, err
	}
	if code != 0 {
		return 0, fmt.Errorf("create packet: %s", string(body))
	}
	var d struct {
		RedPacketID uint64 `json:"redPacketId"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return 0, err
	}
	return d.RedPacketID, nil
}

type stat struct {
	success   int64
	empty     int64
	duplicate int64
	rateLimit int64
	failed    int64
	sumAmount int64
}

func runGrab(clients []*client, packetID uint64) {
	var (
		st      stat
		wg      sync.WaitGroup
		start   = make(chan struct{})
		latMu   sync.Mutex
		latency = make([]time.Duration, 0, len(clients))
	)

	path := fmt.Sprintf("/api/v1/redpacket/%d/grab", packetID)
	for _, c := range clients {
		wg.Add(1)
		go func(c *client) {
			defer wg.Done()
			<-start // 同时起跑：制造瞬时并发峰值

			t0 := time.Now()
			body, code, err := post(c.hc, c.token, path, nil)
			cost := time.Since(t0)

			latMu.Lock()
			latency = append(latency, cost)
			latMu.Unlock()

			if err != nil {
				atomic.AddInt64(&st.failed, 1)
				return
			}
			switch code {
			case 0:
				atomic.AddInt64(&st.success, 1)
				var d struct{ Amount int64 `json:"amount"` }
				if json.Unmarshal(body, &d) == nil {
					atomic.AddInt64(&st.sumAmount, d.Amount)
				}
			case 40906:
				atomic.AddInt64(&st.empty, 1)
			case 40907:
				atomic.AddInt64(&st.duplicate, 1)
			case 42901:
				atomic.AddInt64(&st.rateLimit, 1)
			default:
				atomic.AddInt64(&st.failed, 1)
			}
		}(c)
	}

	wallStart := time.Now()
	close(start)
	wg.Wait()
	wall := time.Since(wallStart)

	report(&st, latency, wall, len(clients))
}

func report(st *stat, latency []time.Duration, wall time.Duration, total int) {
	sort.Slice(latency, func(i, j int) bool { return latency[i] < latency[j] })
	pct := func(p float64) time.Duration {
		if len(latency) == 0 {
			return 0
		}
		idx := int(float64(len(latency)) * p)
		if idx >= len(latency) {
			idx = len(latency) - 1
		}
		return latency[idx]
	}
	var sum time.Duration
	for _, l := range latency {
		sum += l
	}
	avg := time.Duration(0)
	if len(latency) > 0 {
		avg = sum / time.Duration(len(latency))
	}

	fmt.Println("---------- 压测结果 ----------")
	fmt.Printf("总请求      : %d\n", total)
	fmt.Printf("抢到        : %d\n", st.success)
	fmt.Printf("已抢完      : %d\n", st.empty)
	fmt.Printf("重复领取    : %d\n", st.duplicate)
	fmt.Printf("被限流      : %d\n", st.rateLimit)
	fmt.Printf("失败        : %d\n", st.failed)
	fmt.Printf("发出金额    : %d 分\n", st.sumAmount)
	fmt.Println("---------- 性能指标 ----------")
	fmt.Printf("总耗时      : %v\n", wall.Round(time.Millisecond))
	if wall > 0 {
		fmt.Printf("吞吐        : %.0f req/s\n", float64(total)/wall.Seconds())
	}
	fmt.Printf("平均延迟    : %v\n", avg.Round(time.Microsecond))
	fmt.Printf("P50         : %v\n", pct(0.50).Round(time.Microsecond))
	fmt.Printf("P95         : %v\n", pct(0.95).Round(time.Microsecond))
	fmt.Printf("P99         : %v\n", pct(0.99).Round(time.Microsecond))
	if len(latency) > 0 {
		fmt.Printf("最大延迟    : %v\n", latency[len(latency)-1].Round(time.Microsecond))
	}
}

// verify 以服务端返回的详情为准校验，而非相信压测端自己的统计
func verify(owner *client, packetID uint64, wantAmount int64, wantCount int) {
	body, code, err := get(owner.hc, owner.token, fmt.Sprintf("/api/v1/redpacket/%d", packetID))
	if err != nil || code != 0 {
		fmt.Printf("\n校验失败: err=%v code=%d body=%s\n", err, code, string(body))
		return
	}
	var d struct {
		TotalAmount int64 `json:"totalAmount"`
		TotalCount  int   `json:"totalCount"`
		RemainCount int   `json:"remainCount"`
		Records     []struct {
			UserID uint64 `json:"userId"`
			Amount int64  `json:"amount"`
		} `json:"records"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		fmt.Printf("\n校验解析失败: %v\n", err)
		return
	}

	var sum int64
	seen := make(map[uint64]int)
	for _, r := range d.Records {
		sum += r.Amount
		seen[r.UserID]++
	}
	dupUsers := 0
	for _, n := range seen {
		if n > 1 {
			dupUsers++
		}
	}

	fmt.Println("------- 正确性校验(服务端为准) -------")
	fmt.Printf("领取记录数  : %d (期望 %d)\n", len(d.Records), wantCount)
	fmt.Printf("金额之和    : %d 分 (期望 %d)\n", sum, wantAmount)
	fmt.Printf("剩余份数    : %d (期望 0)\n", d.RemainCount)
	fmt.Printf("重复用户    : %d (期望 0)\n", dupUsers)

	ok := len(d.Records) == wantCount && sum == wantAmount && dupUsers == 0
	if ok {
		fmt.Println("\n✅ 无超发、无重复领取、金额守恒")
	} else {
		fmt.Println("\n❌ 校验未通过")
		if len(d.Records) > wantCount {
			fmt.Printf("   超发 %d 份\n", len(d.Records)-wantCount)
		}
		if sum != wantAmount {
			fmt.Printf("   金额偏差 %d 分\n", sum-wantAmount)
		}
	}
}

func post(hc *http.Client, token, path string, payload any) ([]byte, int, error) {
	var rdr io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(http.MethodPost, *baseURL+path, rdr)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return do(hc, req)
}

func get(hc *http.Client, token, path string) ([]byte, int, error) {
	req, err := http.NewRequest(http.MethodGet, *baseURL+path, nil)
	if err != nil {
		return nil, 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return do(hc, req)
}

func do(hc *http.Client, req *http.Request) ([]byte, int, error) {
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, err
	}
	var rb respBody
	if err := json.Unmarshal(raw, &rb); err != nil {
		return raw, -1, nil
	}
	return rb.Data, rb.Code, nil
}
