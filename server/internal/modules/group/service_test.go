package group

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"miniwechat/server/internal/model"
	"miniwechat/server/internal/modules/conversation"
	"miniwechat/server/internal/modules/message"
)

var dbSeq int64

// fakePusher 记录推送，供断言事件扇出
type fakePusher struct {
	events []pushed
}

type pushed struct {
	userID uint64
	event  string
	data   any
}

func (p *fakePusher) SendToUser(userID uint64, event string, data any) {
	p.events = append(p.events, pushed{userID, event, data})
}

func (p *fakePusher) countTo(userID uint64, event string) int {
	n := 0
	for _, e := range p.events {
		if e.userID == userID && e.event == event {
			n++
		}
	}
	return n
}

// setup 内存 sqlite + 建表 + 造 3 个用户，返回 group.Service 与依赖
func setup(t *testing.T) (*Service, *gorm.DB, *fakePusher) {
	t.Helper()
	dsn := fmt.Sprintf("file:memdb%d?mode=memory&cache=shared", atomic.AddInt64(&dbSeq, 1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.User{}, &model.ChatGroup{}, &model.GroupMember{},
		&model.Conversation{}, &model.ConversationMember{}, &model.Message{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for i := uint64(1); i <= 3; i++ {
		if err := db.Create(&model.User{ID: i, Username: usernameOf(i), Nickname: usernameOf(i), Status: 1}).Error; err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}

	convSvc := conversation.NewService(db, nil)
	msgSvc := message.NewService(db, nil) // Send 在 Redis 为 nil 时降级用 DB max(seq)+1
	pusher := &fakePusher{}
	online := func(uint64) bool { return true }
	return NewService(db, convSvc, msgSvc, pusher, online), db, pusher
}

func usernameOf(id uint64) string {
	return "user" + string(rune('0'+id))
}

// 建群：群主 + 2 成员，会话与成员表同步，全员收到建群事件
func TestCreateGroup(t *testing.T) {
	svc, db, pusher := setup(t)
	ctx := context.Background()

	detail, err := svc.Create(ctx, 1, CreateReq{Name: "测试群", MemberIDs: []uint64{2, 3}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if detail.MemberCount != 3 {
		t.Fatalf("want 3 members, got %d", detail.MemberCount)
	}
	if detail.OwnerID != 1 || detail.MyRole != roleOwner {
		t.Fatalf("owner role wrong: owner=%d myRole=%d", detail.OwnerID, detail.MyRole)
	}
	if detail.ConversationID == 0 {
		t.Fatal("group conversation not created")
	}
	// 会话成员应为 3 人
	var cmCount int64
	db.Model(&model.ConversationMember{}).Where("conversation_id = ?", detail.ConversationID).Count(&cmCount)
	if cmCount != 3 {
		t.Fatalf("want 3 conversation members, got %d", cmCount)
	}
	// 3 人都应收到建群事件
	for uid := uint64(1); uid <= 3; uid++ {
		if pusher.countTo(uid, "group.event") == 0 {
			t.Fatalf("user %d did not receive created event", uid)
		}
	}
}

// 邀请：新成员加入群与群会话，成员数递增
func TestInvite(t *testing.T) {
	svc, db, _ := setup(t)
	ctx := context.Background()
	detail, _ := svc.Create(ctx, 1, CreateReq{Name: "群", MemberIDs: []uint64{2}})

	if err := svc.Invite(ctx, 2, detail.ID, []uint64{3}); err != nil {
		t.Fatalf("invite: %v", err)
	}
	var g model.ChatGroup
	db.First(&g, detail.ID)
	if g.MemberCount != 3 {
		t.Fatalf("want 3 members after invite, got %d", g.MemberCount)
	}
	if !svc.convSvc.IsMember(ctx, detail.ConversationID, 3) {
		t.Fatal("invited user not in conversation")
	}
}

// 权限：普通成员不能移人；管理员级别（群主）可移人
func TestRemoveMemberPermission(t *testing.T) {
	svc, _, _ := setup(t)
	ctx := context.Background()
	detail, _ := svc.Create(ctx, 1, CreateReq{Name: "群", MemberIDs: []uint64{2, 3}})

	// 成员 2 移成员 3 → 无权限
	if err := svc.RemoveMember(ctx, 2, detail.ID, 3); err != ErrNoPermission {
		t.Fatalf("want ErrNoPermission, got %v", err)
	}
	// 群主 1 移成员 3 → 成功
	if err := svc.RemoveMember(ctx, 1, detail.ID, 3); err != nil {
		t.Fatalf("owner remove: %v", err)
	}
	if _, role, err := svc.requireMember(ctx, detail.ID, 3); err != ErrNotMember {
		t.Fatalf("user 3 should be removed, got role=%d err=%v", role, err)
	}
}

// 退群：群主退群被拒；普通成员可退
func TestQuit(t *testing.T) {
	svc, _, _ := setup(t)
	ctx := context.Background()
	detail, _ := svc.Create(ctx, 1, CreateReq{Name: "群", MemberIDs: []uint64{2}})

	if err := svc.Quit(ctx, 1, detail.ID); err != ErrOwnerQuit {
		t.Fatalf("owner quit want ErrOwnerQuit, got %v", err)
	}
	if err := svc.Quit(ctx, 2, detail.ID); err != nil {
		t.Fatalf("member quit: %v", err)
	}
}

// 转让：群主转给成员后角色对调
func TestTransfer(t *testing.T) {
	svc, db, _ := setup(t)
	ctx := context.Background()
	detail, _ := svc.Create(ctx, 1, CreateReq{Name: "群", MemberIDs: []uint64{2}})

	if err := svc.Transfer(ctx, 1, detail.ID, 2); err != nil {
		t.Fatalf("transfer: %v", err)
	}
	var g model.ChatGroup
	db.First(&g, detail.ID)
	if g.OwnerID != 2 {
		t.Fatalf("want owner 2, got %d", g.OwnerID)
	}
	if _, role, _ := svc.requireMember(ctx, detail.ID, 1); role != roleMember {
		t.Fatalf("old owner should be member, role=%d", role)
	}
	if _, role, _ := svc.requireMember(ctx, detail.ID, 2); role != roleOwner {
		t.Fatalf("new owner role=%d", role)
	}
}

// 解散：仅群主可解散，解散后群标记失效、成员清空
func TestDissolve(t *testing.T) {
	svc, db, _ := setup(t)
	ctx := context.Background()
	detail, _ := svc.Create(ctx, 1, CreateReq{Name: "群", MemberIDs: []uint64{2}})

	if err := svc.Dissolve(ctx, 2, detail.ID); err != ErrNoPermission {
		t.Fatalf("member dissolve want ErrNoPermission, got %v", err)
	}
	if err := svc.Dissolve(ctx, 1, detail.ID); err != nil {
		t.Fatalf("owner dissolve: %v", err)
	}
	var g model.ChatGroup
	db.First(&g, detail.ID)
	if g.Status != 0 {
		t.Fatalf("group should be dissolved, status=%d", g.Status)
	}
	var mc int64
	db.Model(&model.GroupMember{}).Where("group_id = ?", detail.ID).Count(&mc)
	if mc != 0 {
		t.Fatalf("members should be cleared, got %d", mc)
	}
}
