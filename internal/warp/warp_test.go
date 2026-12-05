//go:build windows

package warp

// Тесты чистых частей: ключи, разбор ответа регистрации (обе формы),
// сборка wg-quick конфига.

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestGenerateKeyPair(t *testing.T) {
	priv, pub, err := generateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(priv)
	if err != nil || len(raw) != 32 {
		t.Fatalf("bad private key: %v len=%d", err, len(raw))
	}
	raw, err = base64.StdEncoding.DecodeString(pub)
	if err != nil || len(raw) != 32 {
		t.Fatalf("bad public key: %v len=%d", err, len(raw))
	}
	priv2, pub2, _ := generateKeyPair()
	if priv == priv2 || pub == pub2 {
		t.Fatal("keys must be random")
	}
}

func TestParseRegistrationNewShape(t *testing.T) {
	resp := []byte(`{
		"id": "dev-123",
		"config": {
			"interface": {"addresses": {"v4": "172.16.0.2/32", "v6": "fd01:5ca1:ab1e:8f1a:2b4c::/128"}},
			"peers": [{"public_key": "bmV3c2VydmVya2V5YmFzZTY0MzJieXRlc2FhYWRkcg==",
				"endpoint": {"v4": "162.159.193.10:2408", "v6": "[2606:4700:d0::a29f:c109]:2408"}}]
		}
	}`)
	c, err := parseRegistration("cHJpdmF0ZWtleWJhc2U2NDMyYnl0ZXNhYWFkZHJlc3M=", resp)
	if err != nil {
		t.Fatal(err)
	}
	if c.DeviceID != "dev-123" {
		t.Fatalf("device id=%q", c.DeviceID)
	}
	if len(c.Addresses) != 2 || c.Addresses[0] != "172.16.0.2/32" {
		t.Fatalf("addresses=%v", c.Addresses)
	}
	if c.PeerKey == "" || c.Endpoint != "162.159.193.10:2408" {
		t.Fatalf("peer=%q endpoint=%q", c.PeerKey, c.Endpoint)
	}
}

func TestParseRegistrationOldShape(t *testing.T) {
	// старые версии API клали адреса в peers[0].config.addresses
	resp := []byte(`{
		"config": {
			"peers": [{"public_key": "cGVlcmp1c3Rmb3J0ZXN0MQ==",
				"config": {"addresses": {"v4": "172.16.0.9/32", "v6": "fd01:5ca1:ab1e::/128"}}}]
		}
	}`)
	c, err := parseRegistration("cHJpdmF0ZWtleWJhc2U2NDMyYnl0ZXNhYWFkZHJlc3M=", resp)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Addresses) != 2 || c.Addresses[0] != "172.16.0.9/32" {
		t.Fatalf("addresses=%v", c.Addresses)
	}
	if c.Endpoint != wgEndpoint {
		t.Fatalf("endpoint=%q, want default", c.Endpoint)
	}
}

func TestParseRegistrationBroken(t *testing.T) {
	if _, err := parseRegistration("priv", []byte(`{"config":{}}`)); err == nil {
		t.Fatal("empty config must fail")
	}
	if _, err := parseRegistration("priv", []byte("not json")); err == nil {
		t.Fatal("garbage must fail")
	}
}

func TestWgQuickConf(t *testing.T) {
	c := &Config{
		PrivateKey: "PRIV",
		Addresses:  []string{"172.16.0.2/32", "fd01::/128"},
		PeerKey:    "PEER",
		Endpoint:   "engage.cloudflareclient.com:2408",
		DNS:        warpDNS,
	}
	conf := c.WgQuickConf()
	for _, want := range []string{
		"[Interface]", "PrivateKey = PRIV",
		"Address = 172.16.0.2/32, fd01::/128",
		"DNS = " + warpDNS,
		"[Peer]", "PublicKey = PEER",
		"AllowedIPs = 0.0.0.0/0, ::/0",
		"Endpoint = engage.cloudflareclient.com:2408",
	} {
		if !strings.Contains(conf, want) {
			t.Fatalf("conf missing %q:\n%s", want, conf)
		}
	}
}

func TestSavedRoundtrip(t *testing.T) {
	m := New(nil)
	m.SetSaved(nil) // no-op
	c := &Config{PrivateKey: "P", Addresses: []string{"172.16.0.2/32"}, PeerKey: "K", Endpoint: wgEndpoint, DNS: warpDNS}
	m.mu.Lock()
	m.cfg = c
	m.mu.Unlock()
	b := m.Saved()
	if b == nil {
		t.Fatal("saved is nil")
	}
	var back Config
	if err := json.Unmarshal(b, &back); err != nil || back.PrivateKey != "P" {
		t.Fatalf("roundtrip: %v %q", err, back.PrivateKey)
	}
	m2 := New(nil)
	m2.SetSaved(b)
	m2.mu.Lock()
	restored := m2.cfg != nil && m2.cfg.PrivateKey == "P"
	m2.mu.Unlock()
	if !restored {
		t.Fatal("restore failed")
	}
}
