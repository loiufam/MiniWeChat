package message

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

// setup 内存 sqlite + 建表；rdb 传 nil 走 DB max(seq) 的降级路径
func setup(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:msgmem%d?mode=memory&cache=shared", atomic.AddInt64(&dbSeq, 1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Conversation{}, &model.ConversationMember{}, &model.Message{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewService(db, nil), db
}

// 删除会话记录后，History 不得返回清除游标（含）之前的消息；minSeq=0 时行为不变
func TestHistoryRespectsMinSeq(t *testing.T) {
	svc, _ := setup(t)
	ctx := context.Background()

	for i := int64(1); i <= 5; i++ {
		_, _, err := svc.Send(ctx, SendInput{
			ConversationID: 1,
			SenderID:       2,
			MsgType:        model.MsgTypeText,
			Content:        fmt.Sprintf("m%d", i),
			ReqID:          fmt.Sprintf("r%d", i),
		})
		if err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}

	// 清除游标为 3：只能看到 4、5（倒序）
	list, err := svc.History(ctx, 1, 0, 3, 30)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(list) != 2 || list[0].Seq != 5 || list[1].Seq != 4 {
		t.Fatalf("history with minSeq=3 = %+v, want seq [5,4]", list)
	}

	// beforeSeq 与 minSeq 组合翻页：5 之前、3 之后只剩 4
	list, err = svc.History(ctx, 1, 5, 3, 30)
	if err != nil {
		t.Fatalf("history page2: %v", err)
	}
	if len(list) != 1 || list[0].Seq != 4 {
		t.Fatalf("history page2 = %+v, want seq [4]", list)
	}

	// minSeq=0：全量可见，不破坏原有行为
	list, err = svc.History(ctx, 1, 0, 0, 30)
	if err != nil {
		t.Fatalf("history no minSeq: %v", err)
	}
	if len(list) != 5 {
		t.Fatalf("history without minSeq = %d msgs, want 5", len(list))
	}
}
