package gateway

// Pusher 向指定用户的所有在线连接投递事件的抽象，业务模块（friend/message）通过它触发推送，
// 避免反向依赖 gateway 具体实现（main 中注入 Hub）
type Pusher interface {
	SendToUser(userID uint64, event string, data any)
}
