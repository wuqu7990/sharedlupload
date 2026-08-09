package yun139

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Share crypto matches the web out-link client used by yun.139.com / AList / OpenList:
// AES-128-CBC, PKCS7 padding, random IV prepended, Base64 envelope. Key is the
// fixed 16-byte string observed in the public share client (not a secret of our app).
var shareAESKey = []byte("PVGDwmcvfs1uV3d1")

func encryptSharePayload(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(shareAESKey)
	if err != nil {
		return "", err
	}
	iv := make([]byte, aes.BlockSize)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return "", err
	}
	padded := pkcs7Pad(raw, aes.BlockSize)
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, padded)
	out := append(iv, ciphertext...)
	return base64.StdEncoding.EncodeToString(out), nil
}

func decryptSharePayload(b64 string) ([]byte, error) {
	b64 = strings.Join(strings.Fields(b64), "")
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		// Some gateways return plain JSON for errors; surface that path to callers.
		trimmed := strings.TrimSpace(b64)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			return []byte(trimmed), nil
		}
		return nil, fmt.Errorf("share payload base64: %w", err)
	}
	if len(raw) < aes.BlockSize {
		return nil, errors.New("share payload too short")
	}
	iv := raw[:aes.BlockSize]
	ciphertext := raw[aes.BlockSize:]
	if len(ciphertext)%aes.BlockSize != 0 {
		return nil, errors.New("share ciphertext not block-aligned")
	}
	block, err := aes.NewCipher(shareAESKey)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ciphertext)

	// Optional gzip layer seen on some share responses.
	if len(plain) > 2 && plain[0] == 0x1f && plain[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(plain))
		if err == nil {
			unzipped, zerr := io.ReadAll(zr)
			_ = zr.Close()
			if zerr == nil {
				return unzipped, nil
			}
		}
	}
	unpadded, err := pkcs7Unpad(plain)
	if err != nil {
		// Best-effort: return trimmed bytes for debug classification by caller.
		return bytes.TrimSpace(plain), nil
	}
	return unpadded, nil
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	pad := blockSize - len(data)%blockSize
	return append(data, bytes.Repeat([]byte{byte(pad)}, pad)...)
}

func pkcs7Unpad(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty pkcs7 data")
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > len(data) || pad > aes.BlockSize {
		return nil, errors.New("invalid pkcs7 padding")
	}
	for i := 0; i < pad; i++ {
		if data[len(data)-1-i] != byte(pad) {
			return nil, errors.New("invalid pkcs7 padding bytes")
		}
	}
	return data[:len(data)-pad], nil
}
