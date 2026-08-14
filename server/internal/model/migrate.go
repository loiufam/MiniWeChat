package model

import "gorm.io/gorm"

// AutoMigrate 开发期自动建表/补列；生产环境改用 golang-migrate 管理版本化迁移
func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&User{},
		&FriendRequest{},
		&FriendRelation{},
		&ChatGroup{},
		&GroupMember{},
		&Conversation{},
		&ConversationMember{},
		&Message{},
		&LoginSession{},
		&RedPacket{},
		&RedPacketRecord{},
	)
}
