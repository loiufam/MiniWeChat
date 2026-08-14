package user

type UpdateMeReq struct {
	Nickname  *string `json:"nickname" binding:"omitempty,min=1,max=32"`
	Avatar    *string `json:"avatar" binding:"omitempty,max=255"`
	Signature *string `json:"signature" binding:"omitempty,max=128"`
	Gender    *int8   `json:"gender" binding:"omitempty,min=0,max=2"`
	Phone     *string `json:"phone" binding:"omitempty"`
}

type ChangePasswordReq struct {
	OldPassword string `json:"oldPassword" binding:"required"`
	NewPassword string `json:"newPassword" binding:"required,min=6,max=64"`
}

// PublicUser 对外公开的用户资料（不含敏感字段）
type PublicUser struct {
	ID        uint64 `json:"id"`
	Username  string `json:"username"`
	Phone     string `json:"phone"`
	Nickname  string `json:"nickname"`
	Avatar    string `json:"avatar"`
	Gender    int8   `json:"gender"`
	Signature string `json:"signature"`
}
