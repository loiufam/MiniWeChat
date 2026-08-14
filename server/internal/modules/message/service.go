package message

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"miniwechat/server/internal/model"
)

var ErrRecallExpired = errors.New("recall window expired")

const (
	recallWindow     = 2 * time.Minute
	hotCacheSize     = 50
	hotCacheTTL      = 24 * time.Hour
)

type SendInput struct {
	ConversationID uint64
	SenderID       uint64
	MsgType        int8
	Content        string
	ReqID          string
}

type Service struct {
	db  *gorm.DB
	rdb *redis.Client
}

func NewService(db *gorm.DB, rdb *redis.Client) *Service {
	return &Service{db: db, rdb: rdb}
}

// Send 发送消息：reqId 幂等 → seq 分配 → 落库 → 更新会话冗余 → 写热点缓存
// 返回 (消息, 是否重复命中)
func (s *Service) Send(ctx context.Context, in SendInput) (*model.Message, bool, error) {
	if in.ReqID != "" {
		var existing model.Message
		err := s.db.WithContext(ctx).
			Where("sender_id = ? AND req_id = ?", in.SenderID, in.ReqID).
			First(&existing).Error
		if err == nil {
			return &existing, true, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, err
		}
	}

	seq, err := s.nextSeq(ctx, in.ConversationID)
	if err != nil {
		return nil, false, err
	}

	msg := model.Message{
		ConversationID: in.ConversationID,
		Seq:            seq,
		SenderID:       in.SenderID,
		MsgType:        in.MsgType,
		Content:        in.Content,
		ReqID:          in.ReqID,
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&msg).Error; err != nil {
			return err
		}
		now := time.Now()
		return tx.Model(&model.Conversation{}).
			Where("id = ?", in.ConversationID).
			Updates(map[string]any{"last_msg_id": msg.ID, "last_msg_at": now}).Error
	})
	if err != nil {
		return nil, false, err
	}

	s.cacheHot(ctx, &msg)
	return &msg, false, nil
}

// nextSeq 会话内递增序列号：Redis INCR；Redis 故障或回灌时对齐 DB max(seq)
func (s *Service) nextSeq(ctx context.Context, convID uint64) (int64, error) {
	// Redis 未配置（如单机/测试）时降级为 DB max(seq)+1
	if s.rdb == nil {
		return s.dbMaxSeq(ctx, convID) + 1, nil
	}
	key := seqKey(convID)
	seq, err := s.rdb.Incr(ctx, key).Result()
	if err == nil {
		// 防冷启动回退：Redis 值落后于 DB 时对齐
		if seq == 1 {
			if dbMax := s.dbMaxSeq(ctx, convID); dbMax > 0 {
				seq, _ = s.rdb.IncrBy(ctx, key, dbMax-1).Result()
			}
		}
		return seq, nil
	}
	// 降级：DB max(seq)+1（单节点部署下可用）
	return s.dbMaxSeq(ctx, convID) + 1, nil
}

func (s *Service) dbMaxSeq(ctx context.Context, convID uint64) int64 {
	var maxSeq int64
	s.db.WithContext(ctx).Model(&model.Message{}).
		Where("conversation_id = ?", convID).
		Select("COALESCE(MAX(seq), 0)").Scan(&maxSeq)
	return maxSeq
}

// History 历史消息：beforeSeq 之前向下翻页（倒序返回，新→旧）；
// minSeq 为本人清除游标（删除会话记录后 seq ≤ minSeq 的消息不可见），0 表示不过滤
func (s *Service) History(ctx context.Context, convID uint64, beforeSeq, minSeq int64, size int) ([]model.Message, error) {
	if size <= 0 || size > 100 {
		size = 30
	}
	q := s.db.WithContext(ctx).Where("conversation_id = ? AND seq > ?", convID, minSeq)
	if beforeSeq > 0 {
		q = q.Where("seq < ?", beforeSeq)
	}
	var list []model.Message
	if err := q.Order("seq DESC").Limit(size).Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// Sync 增量同步：afterSeq 之后向上补齐（正序返回，旧→新）
func (s *Service) Sync(ctx context.Context, convID uint64, afterSeq int64) ([]model.Message, error) {
	var list []model.Message
	if err := s.db.WithContext(ctx).
		Where("conversation_id = ? AND seq > ?", convID, afterSeq).
		Order("seq ASC").Limit(500).
		Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// MarkRead 上报已读游标（仅允许前进），返回生效后的游标
func (s *Service) MarkRead(ctx context.Context, convID, userID uint64, lastReadSeq int64) (int64, error) {
	var member model.ConversationMember
	err := s.db.WithContext(ctx).
		Where("conversation_id = ? AND user_id = ?", convID, userID).
		First(&member).Error
	if err != nil {
		return 0, err
	}
	if lastReadSeq <= member.LastReadSeq {
		return member.LastReadSeq, nil // 幂等：游标不回退
	}
	if err := s.db.WithContext(ctx).Model(&member).
		Update("last_read_seq", lastReadSeq).Error; err != nil {
		return 0, err
	}
	return lastReadSeq, nil
}

// Recall 撤回：发送者本人 + 2 分钟窗口
func (s *Service) Recall(ctx context.Context, msgID, userID uint64) (*model.Message, error) {
	var msg model.Message
	err := s.db.WithContext(ctx).First(&msg, msgID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || msg.SenderID != userID {
		return nil, gorm.ErrRecordNotFound
	}
	if err != nil {
		return nil, err
	}
	if time.Since(msg.CreatedAt) > recallWindow {
		return nil, ErrRecallExpired
	}
	if msg.Status != 1 {
		return &msg, nil // 已撤回，幂等
	}
	if err := s.db.WithContext(ctx).Model(&msg).Update("status", 0).Error; err != nil {
		return nil, err
	}
	msg.Status = 0
	return &msg, nil
}

// cacheHot 热点缓存：最近 50 条（LPUSH + LTRIM）
func (s *Service) cacheHot(ctx context.Context, msg *model.Message) {
	if s.rdb == nil {
		return
	}
	key := hotKey(msg.ConversationID)
	pipe := s.rdb.Pipeline()
	pipe.LPush(ctx, key, fmt.Sprintf("%d", msg.ID))
	pipe.LTrim(ctx, key, 0, hotCacheSize-1)
	pipe.Expire(ctx, key, hotCacheTTL)
	_, _ = pipe.Exec(ctx)
}

func seqKey(convID uint64) string {
	return fmt.Sprintf("conv:seq:%d", convID)
}

func hotKey(convID uint64) string {
	return fmt.Sprintf("msg:hot:%d", convID)
}
