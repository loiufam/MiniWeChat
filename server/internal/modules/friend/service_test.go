package friend

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"miniwechat/server/internal/model"
)

var dbSeq int64

type fakePusher struct {
	count int
}

func (f *fakePusher) SendToUser(userID uint64, event string, data any) { f.count++ }

// setup 内存 sqlite + 建表；online 恒 false
func setup(t *testing.T) (*Service, *gorm.DB, *fakePusher) {
	t.Helper()
	dsn := fmt.Sprintf("file:friendmem%d?mode=memory&cache=shared", atomic.AddInt64(&dbSeq, 1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.FriendRequest{}, &model.FriendRelation{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for i := uint64(1); i <= 2; i++ {
		u := model.User{ID: i, Username: fmt.Sprintf("u%d", i), Nickname: fmt.Sprintf("user%d", i), Status: 1}
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	p := &fakePusher{}
	return NewService(db, p, func(uint64) bool { return false }), db, p
}

// 删除好友时双方之间的申请记录一并清除（新的朋友列表不残留）；
// 之后重新申请写入全新行，可再次走完同意流程
func TestDeleteCleansRequestsAndReapply(t *testing.T) {
	svc, db, _ := setup(t)
	ctx := context.Background()

	// 双向各一条待处理申请（2→1 的那条模拟关系建立前的重复申请）
	fr, err := svc.SendRequest(ctx, 1, SendRequestReq{ToUserID: 2})
	if err != nil {
		t.Fatalf("send 1->2: %v", err)
	}
	if _, err := svc.SendRequest(ctx, 2, SendRequestReq{ToUserID: 1}); err != nil {
		t.Fatalf("send 2->1: %v", err)
	}
	if err := svc.HandleRequest(ctx, 2, fr.ID, "accept"); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if !svc.IsFriend(ctx, 1, 2) {
		t.Fatal("want friends after accept")
	}
	var count int64
	db.Model(&model.FriendRequest{}).Count(&count)
	if count != 2 {
		t.Fatalf("before delete: request rows = %d, want 2", count)
	}

	// 任意一方删除好友：双方之间的申请记录（含反向那条）全部清除
	if err := svc.Delete(ctx, 2, 1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if svc.IsFriend(ctx, 1, 2) {
		t.Fatal("want not friends after delete")
	}
	db.Model(&model.FriendRequest{}).Count(&count)
	if count != 0 {
		t.Fatalf("after delete: request rows = %d, want 0", count)
	}

	// 重新申请：写入全新行（行已清除，不会撞 uk_from_to），可再次同意
	fr2, err := svc.SendRequest(ctx, 1, SendRequestReq{ToUserID: 2, Message: "再加一次"})
	if err != nil {
		t.Fatalf("re-send after delete: %v", err)
	}
	if fr2.Status != 0 || fr2.Message != "再加一次" {
		t.Errorf("new request = (status %d, %q), want (0, 再加一次)", fr2.Status, fr2.Message)
	}
	db.Model(&model.FriendRequest{}).Count(&count)
	if count != 1 {
		t.Errorf("after re-send: request rows = %d, want 1", count)
	}
	if err := svc.HandleRequest(ctx, 2, fr2.ID, "accept"); err != nil {
		t.Fatalf("re-accept: %v", err)
	}
	if !svc.IsFriend(ctx, 1, 2) {
		t.Fatal("want friends again after re-accept")
	}
}

// 被拒的历史申请重新发送时复活同一行（双方从未成为好友，Delete 不会触发清理）
func TestSendRequestRevivesRejected(t *testing.T) {
	svc, db, _ := setup(t)
	ctx := context.Background()

	fr, err := svc.SendRequest(ctx, 1, SendRequestReq{ToUserID: 2})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := svc.HandleRequest(ctx, 2, fr.ID, "reject"); err != nil {
		t.Fatalf("reject: %v", err)
	}

	fr2, err := svc.SendRequest(ctx, 1, SendRequestReq{ToUserID: 2, Message: "再试一次"})
	if err != nil {
		t.Fatalf("re-send after reject: %v", err)
	}
	if fr2.ID != fr.ID {
		t.Errorf("re-send created new row id=%d, want revive row id=%d", fr2.ID, fr.ID)
	}
	if fr2.Status != 0 || fr2.Message != "再试一次" {
		t.Errorf("revived request = (status %d, %q), want (0, 再试一次)", fr2.Status, fr2.Message)
	}
	var count int64
	db.Model(&model.FriendRequest{}).Count(&count)
	if count != 1 {
		t.Errorf("request rows = %d, want 1", count)
	}
}

// 我发出的申请列表补充接收方资料（申请方能展示「向谁申请」与被拒结果）
func TestListRequestsSentIncludesToUser(t *testing.T) {
	svc, _, _ := setup(t)
	ctx := context.Background()

	fr, err := svc.SendRequest(ctx, 1, SendRequestReq{ToUserID: 2})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := svc.HandleRequest(ctx, 2, fr.ID, "reject"); err != nil {
		t.Fatalf("reject: %v", err)
	}

	sent, err := svc.ListRequests(ctx, 1, "sent")
	if err != nil {
		t.Fatalf("list sent: %v", err)
	}
	if len(sent) != 1 {
		t.Fatalf("sent len = %d, want 1", len(sent))
	}
	if sent[0].Status != 2 {
		t.Errorf("status = %d, want 2(已拒绝)", sent[0].Status)
	}
	if sent[0].ToUser == nil || sent[0].ToUser.Nickname != "user2" {
		t.Errorf("toUser = %+v, want nickname user2", sent[0].ToUser)
	}

	// 接收方视角不带 toUser
	received, err := svc.ListRequests(ctx, 2, "received")
	if err != nil {
		t.Fatalf("list received: %v", err)
	}
	if len(received) != 1 || received[0].ToUser != nil {
		t.Errorf("received = %+v, want 1 row without toUser", received)
	}
}

// 待处理申请重复发送幂等复用，且不重复推送
func TestSendRequestPendingIdempotent(t *testing.T) {
	svc, _, p := setup(t)
	ctx := context.Background()

	fr, err := svc.SendRequest(ctx, 1, SendRequestReq{ToUserID: 2})
	if err != nil {
		t.Fatalf("first send: %v", err)
	}
	pushes := p.count

	again, err := svc.SendRequest(ctx, 1, SendRequestReq{ToUserID: 2})
	if err != nil {
		t.Fatalf("duplicate send: %v", err)
	}
	if again.ID != fr.ID {
		t.Errorf("duplicate send id = %d, want reuse %d", again.ID, fr.ID)
	}
	if p.count != pushes {
		t.Errorf("duplicate send pushed %d more times, want 0", p.count-pushes)
	}
}
