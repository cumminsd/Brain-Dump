package crypto_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/testkit"
)

func TestGenerateMasterKey(t *testing.T) {
	k1, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() unexpected error: %v", err)
	}
	if len(k1) != 32 {
		t.Fatalf("expected 32-byte master key, got %d", len(k1))
	}

	k2, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() second call error: %v", err)
	}
	if bytes.Equal(k1, k2) {
		t.Fatal("expected two generated master keys to differ")
	}
}

func TestWrapAndUnwrapMasterKey(t *testing.T) {
	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() error: %v", err)
	}

	passphrase := "correct-horse-battery-staple"
	wrapped1, err := crypto.WrapMasterKey(masterKey, passphrase)
	if err != nil {
		t.Fatalf("WrapMasterKey() error: %v", err)
	}
	wrapped2, err := crypto.WrapMasterKey(masterKey, passphrase)
	if err != nil {
		t.Fatalf("WrapMasterKey() second call error: %v", err)
	}

	if bytes.Equal(wrapped1.Salt, wrapped2.Salt) {
		t.Fatal("expected random salt per wrap")
	}
	if bytes.Equal(wrapped1.Nonce, wrapped2.Nonce) {
		t.Fatal("expected random nonce per wrap")
	}
	if bytes.Equal(wrapped1.Ciphertext, wrapped2.Ciphertext) {
		t.Fatal("expected distinct ciphertexts per wrap")
	}

	unwrapped, err := crypto.UnwrapMasterKey(wrapped1, passphrase)
	if err != nil {
		t.Fatalf("UnwrapMasterKey() error: %v", err)
	}
	if !bytes.Equal(unwrapped, masterKey) {
		t.Fatal("unwrapped master key does not match original")
	}
}

func TestWrapMasterKeyValidation(t *testing.T) {
	validKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() error: %v", err)
	}

	if _, err := crypto.WrapMasterKey(nil, "pass"); !errors.Is(err, crypto.ErrInvalidKeyLength) {
		t.Fatalf("expected ErrInvalidKeyLength for nil key, got %v", err)
	}
	if _, err := crypto.WrapMasterKey(make([]byte, 16), "pass"); !errors.Is(err, crypto.ErrInvalidKeyLength) {
		t.Fatalf("expected ErrInvalidKeyLength for 16-byte key, got %v", err)
	}
	if _, err := crypto.WrapMasterKey(validKey, ""); !errors.Is(err, crypto.ErrInvalidPassphrase) {
		t.Fatalf("expected ErrInvalidPassphrase for empty passphrase, got %v", err)
	}
}

func TestUnwrapMasterKeyErrors(t *testing.T) {
	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() error: %v", err)
	}

	wrapped, err := crypto.WrapMasterKey(masterKey, "right-passphrase")
	if err != nil {
		t.Fatalf("WrapMasterKey() error: %v", err)
	}

	if _, err := crypto.UnwrapMasterKey(wrapped, "wrong-passphrase"); !errors.Is(err, crypto.ErrInvalidPassphrase) {
		t.Fatalf("expected ErrInvalidPassphrase for wrong passphrase, got %v", err)
	}
	if _, err := crypto.UnwrapMasterKey(wrapped, ""); !errors.Is(err, crypto.ErrInvalidPassphrase) {
		t.Fatalf("expected ErrInvalidPassphrase for empty passphrase, got %v", err)
	}

	tamperedCT := wrapped
	tamperedCT.Ciphertext = append([]byte(nil), wrapped.Ciphertext...)
	tamperedCT.Ciphertext[0] ^= 0xFF
	if _, err := crypto.UnwrapMasterKey(tamperedCT, "right-passphrase"); !errors.Is(err, crypto.ErrInvalidPassphrase) {
		t.Fatalf("expected ErrInvalidPassphrase for tampered ciphertext, got %v", err)
	}

	tamperedSalt := wrapped
	tamperedSalt.Salt = append([]byte(nil), wrapped.Salt...)
	tamperedSalt.Salt[0] ^= 0xFF
	if _, err := crypto.UnwrapMasterKey(tamperedSalt, "right-passphrase"); !errors.Is(err, crypto.ErrInvalidPassphrase) {
		t.Fatalf("expected ErrInvalidPassphrase for tampered salt, got %v", err)
	}

	invalidWrapped := crypto.WrappedKey{}
	if _, err := crypto.UnwrapMasterKey(invalidWrapped, "right-passphrase"); err == nil {
		t.Fatal("expected error for empty WrappedKey")
	}
}

func TestNewCipherValidation(t *testing.T) {
	for _, size := range []int{0, 1, 16, 31, 33, 64} {
		var key []byte
		if size > 0 {
			key = make([]byte, size)
		}
		if _, err := crypto.NewCipher(key); !errors.Is(err, crypto.ErrInvalidKeyLength) {
			t.Fatalf("NewCipher(len=%d) expected ErrInvalidKeyLength, got %v", size, err)
		}
	}
}

func TestCipherEncryptDecrypt(t *testing.T) {
	key, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() error: %v", err)
	}
	c, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error: %v", err)
	}

	cases := []struct {
		name string
		data []byte
	}{
		{name: "empty", data: []byte{}},
		{name: "text", data: []byte("hello encrypted mind")},
		{name: "binary", data: []byte{0x00, 0xff, 0x10, 0x20, 0xfe}},
		{name: "large", data: bytes.Repeat([]byte("braindump-e2ee-"), 64*1024)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ct1, err := c.Encrypt(tc.data)
			if err != nil {
				t.Fatalf("Encrypt() error: %v", err)
			}
			ct2, err := c.Encrypt(tc.data)
			if err != nil {
				t.Fatalf("Encrypt() second call error: %v", err)
			}
			if bytes.Equal(ct1, ct2) {
				t.Fatal("expected distinct ciphertexts due to random nonce")
			}

			pt, err := c.Decrypt(ct1)
			if err != nil {
				t.Fatalf("Decrypt() error: %v", err)
			}
			if !bytes.Equal(pt, tc.data) {
				t.Fatalf("decrypted payload mismatch: got %d bytes, want %d bytes", len(pt), len(tc.data))
			}

			tampered := append([]byte(nil), ct1...)
			tampered[len(tampered)-1] ^= 0x01
			if _, err := c.Decrypt(tampered); err == nil {
				t.Fatal("expected error for tampered ciphertext")
			}
		})
	}

	if _, err := c.Decrypt([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected error for truncated ciphertext")
	}
}

func TestCipherEncryptDecryptString(t *testing.T) {
	key, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() error: %v", err)
	}
	c, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error: %v", err)
	}

	inputs := []string{
		"",
		"notes/2026/Project Plan (Final).md",
		"events/2026-11-29T20-30-00.md",
		"日本語/メモ.md",
	}

	for _, in := range inputs {
		enc, err := c.EncryptString(in)
		if err != nil {
			t.Fatalf("EncryptString(%q) error: %v", in, err)
		}
		if strings.ContainsAny(enc, "+/=") {
			t.Fatalf("EncryptString(%q) = %q is not unpadded base64url", in, enc)
		}
		dec, err := c.DecryptString(enc)
		if err != nil {
			t.Fatalf("DecryptString(%q) error: %v", enc, err)
		}
		if dec != in {
			t.Fatalf("DecryptString mismatch: got %q, want %q", dec, in)
		}
	}

	if _, err := c.DecryptString("not!valid!base64url"); err == nil {
		t.Fatal("expected error for invalid base64url string")
	}
}

func TestNewKeyManagerValidation(t *testing.T) {
	if _, err := crypto.NewKeyManager(nil); err == nil {
		t.Fatal("expected error when SecretStore is nil")
	}
}

func TestKeyManagerMasterKey(t *testing.T) {
	ctx := context.Background()
	secrets := testkit.NewFakeSecretStore(nil)
	km, err := crypto.NewKeyManager(secrets)
	if err != nil {
		t.Fatalf("NewKeyManager() error: %v", err)
	}

	// Missing key must return ErrKeyUnavailable.
	if _, err := km.LoadMasterKey(ctx, "mind-1"); !errors.Is(err, crypto.ErrKeyUnavailable) {
		t.Fatalf("expected ErrKeyUnavailable for missing key, got %v", err)
	}

	key, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() error: %v", err)
	}
	if err := km.StoreMasterKey(ctx, "mind-1", key); err != nil {
		t.Fatalf("StoreMasterKey() error: %v", err)
	}

	// Verify exact SecretStore key and base64 encoding.
	raw, err := secrets.GetSecret(ctx, "braindump/mind/mind-1/master_key")
	if err != nil {
		t.Fatalf("GetSecret() error: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || !bytes.Equal(decoded, key) {
		t.Fatalf("stored secret did not match base64 master key")
	}

	loaded, err := km.LoadMasterKey(ctx, "mind-1")
	if err != nil {
		t.Fatalf("LoadMasterKey() error: %v", err)
	}
	if !bytes.Equal(loaded, key) {
		t.Fatal("loaded master key does not match stored key")
	}

	// Empty secret value must return ErrKeyUnavailable.
	if err := secrets.SetSecret(ctx, "braindump/mind/empty-mind/master_key", ""); err != nil {
		t.Fatalf("SetSecret() error: %v", err)
	}
	if _, err := km.LoadMasterKey(ctx, "empty-mind"); !errors.Is(err, crypto.ErrKeyUnavailable) {
		t.Fatalf("expected ErrKeyUnavailable for empty secret, got %v", err)
	}

	// Fail-fast on invalid inputs.
	if err := km.StoreMasterKey(ctx, "", key); err == nil {
		t.Fatal("expected error for empty mindID in StoreMasterKey")
	}
	if err := km.StoreMasterKey(ctx, "mind-1", []byte("short")); !errors.Is(err, crypto.ErrInvalidKeyLength) {
		t.Fatalf("expected ErrInvalidKeyLength for short key, got %v", err)
	}
	if _, err := km.LoadMasterKey(ctx, ""); err == nil {
		t.Fatal("expected error for empty mindID in LoadMasterKey")
	}
}

func TestKeyManagerWrappedKey(t *testing.T) {
	ctx := context.Background()
	secrets := testkit.NewFakeSecretStore(nil)
	km, err := crypto.NewKeyManager(secrets)
	if err != nil {
		t.Fatalf("NewKeyManager() error: %v", err)
	}

	if _, err := km.LoadWrappedKey(ctx, "mind-1"); !errors.Is(err, crypto.ErrKeyUnavailable) {
		t.Fatalf("expected ErrKeyUnavailable for missing wrapped key, got %v", err)
	}

	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() error: %v", err)
	}
	wrapped, err := crypto.WrapMasterKey(masterKey, "vault-pass")
	if err != nil {
		t.Fatalf("WrapMasterKey() error: %v", err)
	}

	if err := km.StoreWrappedKey(ctx, "mind-1", wrapped); err != nil {
		t.Fatalf("StoreWrappedKey() error: %v", err)
	}

	// Verify exact SecretStore key and JSON format.
	raw, err := secrets.GetSecret(ctx, "braindump/mind/mind-1/wrapped_key")
	if err != nil {
		t.Fatalf("GetSecret() error: %v", err)
	}
	var parsed crypto.WrappedKey
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("stored wrapped_key is not valid JSON: %v", err)
	}

	loaded, err := km.LoadWrappedKey(ctx, "mind-1")
	if err != nil {
		t.Fatalf("LoadWrappedKey() error: %v", err)
	}
	unwrapped, err := crypto.UnwrapMasterKey(loaded, "vault-pass")
	if err != nil {
		t.Fatalf("UnwrapMasterKey(loaded) error: %v", err)
	}
	if !bytes.Equal(unwrapped, masterKey) {
		t.Fatal("unwrapped key from loaded WrappedKey does not match")
	}

	if err := secrets.SetSecret(ctx, "braindump/mind/empty-mind/wrapped_key", ""); err != nil {
		t.Fatalf("SetSecret() error: %v", err)
	}
	if _, err := km.LoadWrappedKey(ctx, "empty-mind"); !errors.Is(err, crypto.ErrKeyUnavailable) {
		t.Fatalf("expected ErrKeyUnavailable for empty wrapped_key, got %v", err)
	}

	if err := km.StoreWrappedKey(ctx, "", wrapped); err == nil {
		t.Fatal("expected error for empty mindID in StoreWrappedKey")
	}
	if _, err := km.LoadWrappedKey(ctx, ""); err == nil {
		t.Fatal("expected error for empty mindID in LoadWrappedKey")
	}
}

func TestCipherConcurrentUse(t *testing.T) {
	key, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey() error: %v", err)
	}
	c, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			msg := []byte("concurrent-payload")
			ct, err := c.Encrypt(msg)
			if err != nil {
				t.Errorf("goroutine %d Encrypt error: %v", id, err)
				return
			}
			pt, err := c.Decrypt(ct)
			if err != nil {
				t.Errorf("goroutine %d Decrypt error: %v", id, err)
				return
			}
			if !bytes.Equal(pt, msg) {
				t.Errorf("goroutine %d payload mismatch", id)
			}
		}(i)
	}
	wg.Wait()
}
