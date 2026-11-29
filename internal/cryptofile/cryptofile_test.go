package cryptofile

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestWrapAndChunkRoundTrip(t *testing.T) {
	master := bytes.Repeat([]byte{0x31}, 32)
	key, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := WrapKey(master, key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnwrapKey(master, wrapped)
	if err != nil {
		t.Fatal(err)
	}
	plain := bytes.Repeat([]byte("hello"), 1000)
	ciphertext, err := EncryptChunk(got, plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ciphertext, plain) {
		t.Fatal("ciphertext contains plaintext")
	}
	decoded, err := DecryptChunk(got, ciphertext)
	if err != nil || !bytes.Equal(decoded, plain) {
		t.Fatalf("decrypt mismatch: %v", err)
	}
	ciphertext[len(ciphertext)-1] ^= 1
	if _, err = DecryptChunk(got, ciphertext); err == nil {
		t.Fatal("tampering must fail authentication")
	}
}

func TestStreamingRoundTripAndTamper(t *testing.T) {
	key := bytes.Repeat([]byte{0x72}, 32)
	plain := bytes.Repeat([]byte("stream-data"), 1000)
	var encrypted bytes.Buffer
	if err := EncryptReaderTo(&encrypted, bytes.NewReader(plain), key, 128); err != nil {
		t.Fatal(err)
	}
	var decoded bytes.Buffer
	if err := DecryptReaderTo(&decoded, bytes.NewReader(encrypted.Bytes()), key, 128); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded.Bytes(), plain) {
		t.Fatal("streaming round trip mismatch")
	}
	data := append([]byte(nil), encrypted.Bytes()...)
	data[len(data)-1] ^= 1
	if err := DecryptReaderTo(&bytes.Buffer{}, bytes.NewReader(data), key, 128); err == nil {
		t.Fatal("tampered stream must fail")
	}
	truncated := append([]byte(nil), encrypted.Bytes()[:encrypted.Len()-12]...)
	if err := DecryptReaderTo(&bytes.Buffer{}, bytes.NewReader(truncated), key, 128); err == nil {
		t.Fatal("truncated stream must fail")
	}
}

func TestClientKeyEncodingAndWrongMaster(t *testing.T) {
	dataKey := bytes.Repeat([]byte{3}, 32)
	master := bytes.Repeat([]byte{4}, 32)
	wrapped, err := WrapKey(master, dataKey)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(base64.StdEncoding.EncodeToString(dataKey))
	if err != nil || !bytes.Equal(decoded, dataKey) {
		t.Fatal("key encoding failed")
	}
	if _, err = UnwrapKey(bytes.Repeat([]byte{5}, 32), wrapped); err == nil {
		t.Fatal("wrong master key must fail")
	}
}
