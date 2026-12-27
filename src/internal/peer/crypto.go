package peer

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strings"
)

var codeWords = []string{
	"apple", "amber", "atlas", "cloud", "coral", "crane", "delta", "eagle",
	"flame", "frost", "globe", "haven", "ivory", "jade", "lotus", "lunar",
	"maple", "metro", "nova", "ocean", "olive", "orbit", "pearl", "pine",
	"prism", "pulse", "river", "robin", "solar", "spark", "stone", "swift",
	"tiger", "vivid", "whale", "zephyr",
}

// GenerateSixDigitPIN 生成 6 位局域网配对 PIN（如 482-916）
func GenerateSixDigitPIN() (string, error) {
	return generateSixDigitPIN(rand.Reader)
}

func generateSixDigitPIN(random io.Reader) (string, error) {
	n, err := rand.Int(random, big.NewInt(900000))
	if err != nil {
		return "", err
	}
	v := 100000 + n.Int64()
	return fmt.Sprintf("%03d-%03d", v/1000, v%1000), nil
}

// GeneratePublicPairCode 生成易读的公网配对码（如 8492-jade-fox）
func GeneratePublicPairCode() (string, error) {
	return generatePublicPairCode(rand.Reader)
}

func generatePublicPairCode(random io.Reader) (string, error) {
	num, err := rand.Int(random, big.NewInt(9000))
	if err != nil {
		return "", err
	}
	w1Idx, err := rand.Int(random, big.NewInt(int64(len(codeWords))))
	if err != nil {
		return "", err
	}
	w2Idx, err := rand.Int(random, big.NewInt(int64(len(codeWords))))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%04d-%s-%s", 1000+num.Int64(), codeWords[w1Idx.Int64()], codeWords[w2Idx.Int64()]), nil
}

// NormalizeCode 规范化用户输入的配对码/PIN（忽略空格与大小写）
func NormalizeCode(code string) string {
	s := strings.ToLower(strings.TrimSpace(code))
	s = strings.ReplaceAll(s, " ", "")
	return s
}

// DeriveRelayTopic 从配对码单向派生匿名中继频道名（创建方 -> 加入方，中继服务器无法反推配对码）
func DeriveRelayTopic(code string) string {
	norm := NormalizeCode(code)
	sum := sha256.Sum256([]byte("appsync-relay-topic-v1:" + norm))
	return "appsync-" + hex.EncodeToString(sum[:12])
}

// DeriveRelayReplyTopic 从配对码派生双向回传频道名（加入方 -> 创建方，共享同一配对码 E2EE 密钥）
func DeriveRelayReplyTopic(code string) string {
	norm := NormalizeCode(code)
	sum := sha256.Sum256([]byte("appsync-relay-reply-v1:" + norm))
	return "appsync-" + hex.EncodeToString(sum[:12])
}

// DeriveAuthToken 从 PIN 派生 HTTP 鉴权令牌
func DeriveAuthToken(pin string) string {
	norm := strings.ReplaceAll(NormalizeCode(pin), "-", "")
	sum := sha256.Sum256([]byte("appsync-lan-auth-v1:" + norm))
	return hex.EncodeToString(sum[:16])
}

// EncryptPayload 使用配对码派生 AES-256-GCM 密钥，先 gzip 压缩再端到端加密
func EncryptPayload(code string, plaintext []byte) (string, error) {
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(plaintext); err != nil {
		return "", err
	}
	if err := gw.Close(); err != nil {
		return "", err
	}

	key := sha256.Sum256([]byte("appsync-e2ee-key-v1:" + NormalizeCode(code)))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, gzBuf.Bytes(), nil)
	return "APPSYNC_E2EE_V1:" + base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptPayload 使用配对码解密并解压端到端密文
func DecryptPayload(code string, encoded string) ([]byte, error) {
	encoded = strings.TrimSpace(encoded)
	if !strings.HasPrefix(encoded, "APPSYNC_E2EE_V1:") {
		return nil, errors.New("无效的加密清单格式")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, "APPSYNC_E2EE_V1:"))
	if err != nil {
		return nil, fmt.Errorf("密文解码失败: %w", err)
	}

	key := sha256.Sum256([]byte("appsync-e2ee-key-v1:" + NormalizeCode(code)))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("密文数据不完整")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	gzBytes, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, errors.New("配对码不正确或密文已损坏，解密失败")
	}

	gr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	return io.ReadAll(io.LimitReader(gr, 20<<20))
}
