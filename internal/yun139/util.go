package yun139

import (
	"math/rand"
)

const randomAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

func randomString(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = randomAlphabet[rand.Intn(len(randomAlphabet))]
	}
	return string(b)
}

const hexAlphabet = "0123456789ABCDEF"

func randomHexUpper(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = hexAlphabet[rand.Intn(len(hexAlphabet))]
	}
	return string(b)
}
