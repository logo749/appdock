package auth

import "golang.org/x/crypto/bcrypt"

// MinPasswordLen 契约：新密码至少 10 字符（T010 在 handler 层校验）。
const MinPasswordLen = 10

// HashPassword 生成 bcrypt 哈希（入库存储）。
func HashPassword(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

// CheckPassword 常量时间比较密码与哈希。
func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
