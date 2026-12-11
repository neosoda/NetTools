package secret

import "errors"

// Manager handles encryption/decryption of secrets.
// Uses DPAPI on Windows, AES-256-GCM fallback elsewhere.
type Manager struct{}

func New() *Manager {
	return &Manager{}
}

func (m *Manager) Encrypt(plaintext string) ([]byte, error) {
	if plaintext == "" {
		return nil, nil
	}
	return encryptPlatform(plaintext)
}

func (m *Manager) Decrypt(ciphertext []byte) (string, error) {
	if len(ciphertext) == 0 {
		return "", nil
	}
	return decryptPlatform(ciphertext)
}

var ErrDecryptFailed = errors.New("failed to decrypt secret")

// EncryptForTransfer encrypts a secret so that another account of the same
// computer can read it: on Windows, DPAPI with machine scope instead of user
// scope. It is used to hand credentials over to the Windows service, which
// re-encrypts them for its own account at startup (see NeedsRewrap).
func (m *Manager) EncryptForTransfer(plaintext string) ([]byte, error) {
	if plaintext == "" {
		return nil, nil
	}
	return encryptTransfer(plaintext)
}

// NeedsRewrap reports a secret encrypted by EncryptForTransfer that should be
// re-encrypted with Encrypt by the account that will use it.
func (m *Manager) NeedsRewrap(ciphertext []byte) bool {
	return len(ciphertext) > len(transferPrefix) && string(ciphertext[:len(transferPrefix)]) == transferPrefix
}

const transferPrefix = "dpapi-machine:"
