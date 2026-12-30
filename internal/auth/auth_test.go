package auth

import "testing"

func TestHashAndCheckPassword(t *testing.T) {
	hash, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(hash, "correct-horse-battery") {
		t.Fatal("正确密码应通过")
	}
	if CheckPassword(hash, "wrong-password") {
		t.Fatal("错误密码应拒绝")
	}
	if hash == "correct-horse-battery" {
		t.Fatal("哈希不得为明文")
	}
}

func TestHashUnique(t *testing.T) {
	h1, _ := HashPassword("same-password-123")
	h2, _ := HashPassword("same-password-123")
	if h1 == h2 {
		t.Fatal("bcrypt 盐值应使相同密码哈希不同")
	}
}
