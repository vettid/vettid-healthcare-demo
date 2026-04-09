package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"testing"
)

func TestConnectionManager_AddRemoveOperator(t *testing.T) {
	cm := NewConnectionManager(nil, "test-vault")

	cm.AddOperator("alice@healthcorp.dev", "billing", "conn-1")
	cm.AddOperator("bob@healthcorp.dev", "physician", "conn-2")

	if len(cm.ListOperators()) != 2 {
		t.Errorf("expected 2 operators, got %d", len(cm.ListOperators()))
	}

	cm.RemoveOperator("alice@healthcorp.dev")
	if len(cm.ListOperators()) != 1 {
		t.Errorf("expected 1 operator after remove, got %d", len(cm.ListOperators()))
	}
}

func TestConnectionManager_GetMissingOperator(t *testing.T) {
	cm := NewConnectionManager(nil, "test-vault")

	_, err := cm.GetConnection("nonexistent@example.com")
	if err == nil {
		t.Error("expected error for missing operator")
	}
}

func TestConnectionManager_GetExistingOperator(t *testing.T) {
	cm := NewConnectionManager(nil, "test-vault")
	cm.AddOperator("carol@healthcorp.dev", "admin", "conn-3")

	op, err := cm.GetConnection("carol@healthcorp.dev")
	if err != nil {
		t.Fatalf("get operator: %v", err)
	}
	if op.Email != "carol@healthcorp.dev" {
		t.Errorf("email mismatch: %s", op.Email)
	}
	if op.Role != "admin" {
		t.Errorf("role mismatch: %s", op.Role)
	}
	if op.ConnectionID != "conn-3" {
		t.Errorf("connection_id mismatch: %s", op.ConnectionID)
	}
}

// Verify that the demo service's deriveConnectionKey produces a 32-byte key
// matching the same algorithm as the org vault. If these get out of sync the
// E2EE between demo service and org vault will silently break.
func TestDemoService_X25519AndDeriveConnectionKey(t *testing.T) {
	// Two parties generate keypairs
	curve := ecdh.X25519()
	alice, _ := curve.GenerateKey(rand.Reader)
	vault, _ := curve.GenerateKey(rand.Reader)

	aliceShared, _ := alice.ECDH(vault.PublicKey())
	vaultShared, _ := vault.ECDH(alice.PublicKey())

	if !bytes.Equal(aliceShared, vaultShared) {
		t.Fatal("ECDH should produce the same shared secret on both sides")
	}

	aliceKey, err := deriveConnectionKey(aliceShared)
	if err != nil {
		t.Fatalf("alice derive: %v", err)
	}
	vaultKey, err := deriveConnectionKey(vaultShared)
	if err != nil {
		t.Fatalf("vault derive: %v", err)
	}

	if !bytes.Equal(aliceKey, vaultKey) {
		t.Error("both sides should derive the same connection key")
	}
	if len(aliceKey) != 32 {
		t.Errorf("expected 32-byte key, got %d", len(aliceKey))
	}
}

func TestDemoService_EncryptDecryptRoundtrip(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	plaintext := []byte(`{"credential_id":"x","query":"SELECT 1"}`)

	ct, err := encryptXChaCha20(key, plaintext)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	pt, err := decryptXChaCha20(key, ct)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if !bytes.Equal(pt, plaintext) {
		t.Errorf("roundtrip failed: %q != %q", pt, plaintext)
	}
}
