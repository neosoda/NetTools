package secret

import "testing"

// TestTransferRoundTrip: a secret handed over to another account (machine
// scope on Windows) decrypts, is flagged for re-encryption, and the
// re-encrypted form no longer is.
func TestTransferRoundTrip(t *testing.T) {
	t.Setenv("NETTOOLS_SECRET_KEY", "test-only")
	m := New()
	moved, err := m.EncryptForTransfer("Sim-Pass-42")
	if err != nil {
		t.Fatal(err)
	}
	if !m.NeedsRewrap(moved) {
		t.Fatal("transfer secret not flagged for re-encryption")
	}
	plain, err := m.Decrypt(moved)
	if err != nil || plain != "Sim-Pass-42" {
		t.Fatalf("transfer secret: %q %v", plain, err)
	}
	local, err := m.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	if m.NeedsRewrap(local) {
		t.Fatal("account secret flagged for re-encryption")
	}
	if got, err := m.Decrypt(local); err != nil || got != "Sim-Pass-42" {
		t.Fatalf("account secret: %q %v", got, err)
	}
	if empty, _ := m.EncryptForTransfer(""); empty != nil {
		t.Fatal("empty secret must stay empty")
	}
}
