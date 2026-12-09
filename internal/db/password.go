package db

import (
	"crypto/rand"
	"math/big"

	"github.com/LucasionGS/webman/internal/apperr"
)

// PasswordLength is the length of generated passwords.
const PasswordLength = 24

// passwordAlphabet avoids quotes, backslashes and shell metacharacters so a
// generated password can be pasted into env files, option files and shells as is.
const passwordAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// GeneratePassword returns a random password of n letters and digits (n <= 0 = PasswordLength).
// 24 characters carry about 142 bits of entropy.
func GeneratePassword(n int) (string, error) {
	if n <= 0 {
		n = PasswordLength
	}
	max := big.NewInt(int64(len(passwordAlphabet)))
	out := make([]byte, n)
	for i := range out {
		k, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", apperr.Wrap(apperr.General, err, "Failed to generate a password.")
		}
		out[i] = passwordAlphabet[k.Int64()]
	}
	return string(out), nil
}
