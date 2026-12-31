package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"math/big"
	"strings"
)

const (
	TokenPrefix   = "pkg_"
	tokenBodyLen  = 40
	sessionIDLen  = 43
	base62Charset = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

func randomString(n int) (string, error) {
	var b strings.Builder
	max := big.NewInt(int64(len(base62Charset)))
	for i := 0; i < n; i++ {
		idx, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(base62Charset[idx.Int64()])
	}
	return b.String(), nil
}

func NewTokenSecret() (string, error) {
	body, err := randomString(tokenBodyLen)
	if err != nil {
		return "", err
	}
	return TokenPrefix + body, nil
}

func NewSessionID() (string, error) {
	return randomString(sessionIDLen)
}

func HashSecret(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func LooksLikeToken(s string) bool {
	return strings.HasPrefix(s, TokenPrefix) && len(s) == len(TokenPrefix)+tokenBodyLen
}
