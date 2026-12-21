package shortcode

import (
	"crypto/rand"
	"fmt"
)

const (
	// Alphabet is URL-safe Base62 (62^7 ≈ 3.52 trillion unique codes).
	Alphabet      = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	DefaultLength = 7
)

// Generate returns a cryptographically random Base62 string using unbiased rejection sampling.
func Generate(length int) (string, error) {
	if length <= 0 {
		length = DefaultLength
	}
	const alphabetLen = byte(len(Alphabet)) // 62
	// Largest multiple of 62 <= 255 is 248 (4 * 62); reject >= 248 to eliminate modulo bias.
	const maxUnbiased = byte(248)

	out := make([]byte, 0, length)
	buf := make([]byte, length*2)

	for len(out) < length {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("crypto/rand read: %w", err)
		}
		for _, b := range buf {
			if b < maxUnbiased {
				out = append(out, Alphabet[b%alphabetLen])
				if len(out) == length {
					break
				}
			}
		}
	}
	return string(out), nil
}
