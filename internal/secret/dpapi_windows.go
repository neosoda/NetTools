//go:build windows

package secret

import (
	"encoding/hex"
	"strings"

	"github.com/billgraziano/dpapi"
)

func encryptPlatform(plaintext string) ([]byte, error) {
	// dpapi.Encrypt returns an encrypted hex string (user scope)
	encrypted, err := dpapi.Encrypt(plaintext)
	if err != nil {
		return nil, err
	}
	return []byte(encrypted), nil
}

// encryptTransfer uses the machine scope: any account of this computer can
// decrypt, so the database stays protected by the data folder ACL until the
// service re-encrypts the secret for its own account.
func encryptTransfer(plaintext string) ([]byte, error) {
	enc, err := dpapi.EncryptBytesMachineLocal([]byte(plaintext))
	if err != nil {
		return nil, err
	}
	return []byte(transferPrefix + hex.EncodeToString(enc)), nil
}

func decryptPlatform(ciphertext []byte) (string, error) {
	s := string(ciphertext)
	if strings.HasPrefix(s, transferPrefix) {
		raw, err := hex.DecodeString(strings.TrimPrefix(s, transferPrefix))
		if err != nil {
			return "", ErrDecryptFailed
		}
		plain, err := dpapi.DecryptBytes(raw)
		if err != nil {
			return "", ErrDecryptFailed
		}
		return string(plain), nil
	}
	// dpapi.Decrypt expects the encrypted hex string
	result, err := dpapi.Decrypt(s)
	if err != nil {
		return "", ErrDecryptFailed
	}
	return result, nil
}
