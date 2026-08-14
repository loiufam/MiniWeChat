package conversation

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"miniwechat/server/internal/model"
)

var dbSeq int64

// setup 内存 sqlite + 建表；rdb 传 nil，验证「缓存不可用时一律回源查库」的降级路径
func setup(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:convmem%d?mode=memory&cache=shared", atomic.AddInt64(&dbSeq, 1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.User{}, &model.ChatGroup{}, &model.FriendRelation{},
		&model.Conversation{}, &model.ConversationMember{}, &model.Message{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewService(db, nil), db
}

func seedUser(t *testing.T, db *gorm.DB, id uint64, nickname string) {
	t.Helper()
	name := fmt.Sprintf("u%d", id)
	if err := db.Create(&model.User{ID: id, Username: name, Nickname: nickname, Status: 1}).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

// seedMsg 造消息；createdAt 显式给定，用于验证列表排序按最新消息时间倒序
func seedMsg(t *testing.T, db *gorm.DB, convID uint64, seq int64, sender uint64, msgType int8, content string, createdAt time.Time) {
	t.Helper()
	msg := model.Message{
		ConversationID: convID,
		Seq:            seq,
		SenderID:       sender,
		MsgType:        msgType,
		Content:        content,
		ReqID:          fmt.Sprintf("req-%d-%d", convID, seq),
		Status:         1,
		CreatedAt:      createdAt,
	}
	if err := db.Create(&msg).Error; err != nil {
		t.Fatalf("seed msg: %v", err)
	}
}

// 单聊列表：取对端昵称、最后一条消息预览、未读数 = maxSeq - lastReadSeq
func TestListSingleConversation(t *testing.T) {
	svc, db := setup(t)
	ctx := context.Background()
	seedUser(t, db, 1, "Alice")
	seedUser(t, db, 2, "Bob")

	conv, err := svc.OpenSingle(ctx, 1, 2)
	if err != nil {
		t.Fatalf("open single: %v", err)
	}

	base := time.Now().Add(-time.Hour)
	seedMsg(t, db, conv.ID, 1, 2, model.MsgTypeText, "hi", base)
	seedMsg(t, db, conv.ID, 2, 2, model.MsgTypeText, "hello again", base.Add(time.Minute))

	items, err := svc.List(ctx, 1)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("want 1 item, got %d", len(items))
	}
	it := items[0]
	if it.Name != "Bob" {
		t.Errorf("name = %q, want Bob", it.Name)
	}
	if it.TargetID != 2 {
		t.Errorf("targetId = %d, want 2", it.TargetID)
	}
	// 必须取 seq 最大的那条，而不是任意一条
	if it.MaxSeq != 2 || it.LastMsgContent != "hello again" {
		t.Errorf("last msg = (seq %d, %q), want (2, \"hello again\")", it.MaxSeq, it.LastMsgContent)
	}
	if it.Unread != 2 {
		t.Errorf("unread = %d, want 2", it.Unread)
	}
}

// 各消息类型的列表预览文案：图片/文件/红包/系统通知显示占位符，文本原样（超长截断）
func TestPreviewByMsgType(t *testing.T) {
	cases := []struct {
		msgType int8
		content string
		want    string
	}{
		{model.MsgTypeText, "你好", "你好"},
		{model.MsgTypeImage, `{"url":"https://x/y.png"}`, "[图片]"},
		{model.MsgTypeFile, `{"name":"a.zip"}`, "[文件]"},
		{model.MsgTypeSystem, "系统升级", "[系统通知]"},
		{model.MsgTypeRedPacket, `{"redPacketId":1,"blessing":"恭喜发财"}`, "[红包]"},
	}
	for _, c := range cases {
		if got := preview(model.Message{MsgType: c.msgType, Content: c.content}); got != c.want {
			t.Errorf("preview(type=%d) = %q, want %q", c.msgType, got, c.want)
		}
	}
}

// 好友备注优先于对端昵称（批量查询改造后仍需保持该覆盖顺序）
func TestListRemarkOverridesNickname(t *testing.T) {
	svc, db := setup(t)
	ctx := context.Background()
	seedUser(t, db, 1, "Alice")
	seedUser(t, db, 2, "Bob")
	if err := db.Create(&model.FriendRelation{UserID: 1, FriendID: 2, Remark: "老王", Status: 1}).Error; err != nil {
		t.Fatalf("seed relation: %v", err)
	}
	if _, err := svc.OpenSingle(ctx, 1, 2); err != nil {
		t.Fatalf("open single: %v", err)
	}

	items, err := svc.List(ctx, 1)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if items[0].Name != "老王" {
		t.Errorf("name = %q, want 老王", items[0].Name)
	}

	// 反向：对端视角看不到 user1 设置的备注
	reverse, err := svc.List(ctx, 2)
	if err != nil {
		t.Fatalf("list reverse: %v", err)
	}
	if reverse[0].Name != "Alice" {
		t.Errorf("reverse name = %q, want Alice", reverse[0].Name)
	}
}

// 多会话：验证批量查询不串行、每个会话各自取到自己 seq 最大的消息，且按时间倒序
func TestListMultipleConversationsOrderAndIsolation(t *testing.T) {
	svc, db := setup(t)
	ctx := context.Background()
	for i := uint64(1); i <= 4; i++ {
		seedUser(t, db, i, fmt.Sprintf("user%d", i))
	}
	if err := db.Create(&model.ChatGroup{ID: 9, Name: "技术群", OwnerID: 1, Status: 1}).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}

	convA, _ := svc.OpenSingle(ctx, 1, 2)
	convB, _ := svc.OpenSingle(ctx, 1, 3)
	convG, err := svc.OpenGroup(ctx, 9, []uint64{1, 2, 3})
	if err != nil {
		t.Fatalf("open group: %v", err)
	}
	// 会话 D 无任何消息，应排在最后
	convD, _ := svc.OpenSingle(ctx, 1, 4)

	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.Local)
	seedMsg(t, db, convA.ID, 1, 2, model.MsgTypeText, "A-old", base)
	seedMsg(t, db, convA.ID, 5, 2, model.MsgTypeText, "A-new", base.Add(10*time.Minute))
	seedMsg(t, db, convB.ID, 1, 3, model.MsgTypeImage, "", base.Add(30*time.Minute))
	seedMsg(t, db, convG.ID, 3, 2, model.MsgTypeFile, "", base.Add(20*time.Minute))

	items, err := svc.List(ctx, 1)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("want 4 items, got %d", len(items))
	}

	wantOrder := []uint64{convB.ID, convG.ID, convA.ID, convD.ID}
	for i, want := range wantOrder {
		if items[i].ID != want {
			t.Fatalf("order[%d] = conv %d, want conv %d", i, items[i].ID, want)
		}
	}

	byID := make(map[uint64]ListItem, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	// 每个会话必须拿到自己的最后一条，不能被其它会话的 max(seq) 串到
	if got := byID[convA.ID]; got.MaxSeq != 5 || got.LastMsgContent != "A-new" {
		t.Errorf("convA last = (%d, %q), want (5, \"A-new\")", got.MaxSeq, got.LastMsgContent)
	}
	if got := byID[convB.ID]; got.LastMsgContent != "[图片]" {
		t.Errorf("convB preview = %q, want [图片]", got.LastMsgContent)
	}
	if got := byID[convG.ID]; got.Name != "技术群" || got.LastMsgContent != "[文件]" || got.TargetID != 9 {
		t.Errorf("group item = %+v, want name=技术群 preview=[文件] target=9", got)
	}
	if got := byID[convD.ID]; got.LastMsgAt != nil || got.MaxSeq != 0 || got.Unread != 0 {
		t.Errorf("empty conv item = %+v, want no last msg and zero unread", got)
	}
}

// 删除会话记录：会话从列表隐藏；对端发新消息后重现且未读只计新消息；非成员不可删除
func TestClearConversation(t *testing.T) {
	svc, db := setup(t)
	ctx := context.Background()
	seedUser(t, db, 1, "Alice")
	seedUser(t, db, 2, "Bob")

	conv, _ := svc.OpenSingle(ctx, 1, 2)
	if peer, ok := svc.SinglePeer(ctx, conv.ID, 1); !ok || peer != 2 {
		t.Fatalf("singlePeer = (%d, %v), want (2, true)", peer, ok)
	}
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.Local)
	seedMsg(t, db, conv.ID, 1, 2, model.MsgTypeText, "old-1", base)
	seedMsg(t, db, conv.ID, 2, 2, model.MsgTypeText, "old-2", base.Add(time.Minute))

	if err := svc.Clear(ctx, conv.ID, 1); err != nil {
		t.Fatalf("clear: %v", err)
	}
	items, err := svc.List(ctx, 1)
	if err != nil {
		t.Fatalf("list after clear: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("after clear: want empty list, got %+v", items)
	}
	if got := svc.ClearedSeq(ctx, conv.ID, 1); got != 2 {
		t.Fatalf("clearedSeq = %d, want 2", got)
	}

	// 对端再发新消息：会话重现，未读只算新消息，预览为最新一条
	seedMsg(t, db, conv.ID, 3, 2, model.MsgTypeText, "new-1", base.Add(2*time.Minute))
	items, err = svc.List(ctx, 1)
	if err != nil {
		t.Fatalf("list after new msg: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("after new msg: want 1 item, got %d", len(items))
	}
	if items[0].Unread != 1 || items[0].LastMsgContent != "new-1" {
		t.Errorf("revived item = %+v, want unread=1 preview=new-1", items[0])
	}

	// 非成员删除会话记录应报 ErrNotMember
	if err := svc.Clear(ctx, conv.ID, 999); !errors.Is(err, ErrNotMember) {
		t.Errorf("clear as non-member: err = %v, want ErrNotMember", err)
	}
}

// 已读游标推进后未读数归零，且不出现负数
func TestListUnreadNeverNegative(t *testing.T) {
	svc, db := setup(t)
	ctx := context.Background()
	seedUser(t, db, 1, "Alice")
	seedUser(t, db, 2, "Bob")
	conv, _ := svc.OpenSingle(ctx, 1, 2)
	seedMsg(t, db, conv.ID, 3, 2, model.MsgTypeText, "hi", time.Now())

	// 游标超过 maxSeq（例如撤回后 max 回退）时未读数不应为负
	if err := db.Model(&model.ConversationMember{}).
		Where("conversation_id = ? AND user_id = ?", conv.ID, 1).
		Update("last_read_seq", 10).Error; err != nil {
		t.Fatalf("update cursor: %v", err)
	}

	items, err := svc.List(ctx, 1)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if items[0].Unread != 0 {
		t.Errorf("unread = %d, want 0", items[0].Unread)
	}
}

// 无任何会话时返回空列表而非 nil，避免客户端拿到 null
func TestListEmpty(t *testing.T) {
	svc, db := setup(t)
	seedUser(t, db, 1, "Alice")

	items, err := svc.List(context.Background(), 1)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if items == nil {
		t.Fatal("items = nil, want empty slice")
	}
	if len(items) != 0 {
		t.Errorf("len = %d, want 0", len(items))
	}
}

// MemberIDs 在 rdb 为 nil（缓存不可用）时仍应正确回源，且成员变更后结果随之更新
func TestMemberIDsFallbackWithoutCache(t *testing.T) {
	svc, db := setup(t)
	ctx := context.Background()
	for i := uint64(1); i <= 3; i++ {
		seedUser(t, db, i, fmt.Sprintf("user%d", i))
	}
	if err := db.Create(&model.ChatGroup{ID: 7, Name: "g", OwnerID: 1, Status: 1}).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	conv, err := svc.OpenGroup(ctx, 7, []uint64{1, 2, 3})
	if err != nil {
		t.Fatalf("open group: %v", err)
	}

	if got := svc.MemberIDs(ctx, conv.ID); len(got) != 3 {
		t.Fatalf("members = %v, want 3", got)
	}
	if err := svc.RemoveMember(ctx, conv.ID, 3); err != nil {
		t.Fatalf("remove member: %v", err)
	}
	got := svc.MemberIDs(ctx, conv.ID)
	if len(got) != 2 {
		t.Fatalf("members after remove = %v, want 2", got)
	}
	for _, id := range got {
		if id == 3 {
			t.Errorf("removed member 3 still present in %v", got)
		}
	}
}
