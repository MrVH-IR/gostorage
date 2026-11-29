// Package cryptofile provides authenticated streaming encryption for file chunks.
package cryptofile

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
)

const keySize = 32

// GenerateKey creates a random AES-256 data key.
func GenerateKey() ([]byte, error) {
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

func cipherFor(key []byte) (cipher.AEAD, error) {
	if len(key) != keySize {
		return nil, fmt.Errorf("encryption key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// WrapKey encrypts a data key with a 32-byte master key.
func WrapKey(masterKey, dataKey []byte) (string, error) {
	aead, err := cipherFor(masterKey)
	if err != nil {
		return "", err
	}
	if len(dataKey) != keySize {
		return "", fmt.Errorf("data key must be 32 bytes")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := append(nonce, aead.Seal(nil, nonce, dataKey, []byte("gostorage:v2:file-key"))...)
	return base64.RawStdEncoding.EncodeToString(out), nil
}

// UnwrapKey decrypts a data key wrapped by WrapKey.
func UnwrapKey(masterKey []byte, wrapped string) ([]byte, error) {
	aead, err := cipherFor(masterKey)
	if err != nil {
		return nil, err
	}
	data, err := base64.RawStdEncoding.DecodeString(wrapped)
	if err != nil || len(data) < aead.NonceSize()+aead.Overhead() {
		return nil, fmt.Errorf("invalid wrapped key")
	}
	key, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], []byte("gostorage:v2:file-key"))
	if err != nil || len(key) != keySize {
		return nil, fmt.Errorf("cannot unwrap file key")
	}
	return key, nil
}

// EncryptChunk returns a nonce-prefixed AES-GCM ciphertext for plain chunk data.
func EncryptChunk(key, plaintext []byte) ([]byte, error) {
	aead, err := cipherFor(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return append(nonce, aead.Seal(nil, nonce, plaintext, nil)...), nil
}

// DecryptChunk authenticates and decrypts a nonce-prefixed AES-GCM ciphertext.
func DecryptChunk(key, ciphertext []byte) ([]byte, error) {
	aead, err := cipherFor(key)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < aead.NonceSize()+aead.Overhead() {
		return nil, fmt.Errorf("ciphertext is too short")
	}
	nonce := ciphertext[:aead.NonceSize()]
	return aead.Open(nil, nonce, ciphertext[aead.NonceSize():], nil)
}

// EncryptReaderTo streams plaintext through AES-GCM in bounded-size records.
func EncryptReaderTo(dst io.Writer, src io.Reader, key []byte, recordSize int) error {
	if recordSize < 1 || recordSize > 1<<20 {
		return fmt.Errorf("record size must be between 1 and 1 MiB")
	}
	aead, err := cipherFor(key)
	if err != nil {
		return err
	}
	if _, err = dst.Write([]byte("GSE2")); err != nil {
		return err
	}
	var totalRecords uint64
	buf := make([]byte, recordSize)
	for {
		n, readErr := io.ReadFull(src, buf)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return readErr
		}
		if n > 0 {
			totalRecords++
			nonce := make([]byte, aead.NonceSize())
			if _, err = rand.Read(nonce); err != nil {
				return err
			}
			sealed := aead.Seal(nil, nonce, buf[:n], nil)
			var length [4]byte
			binary.BigEndian.PutUint32(length[:], uint32(n))
			if _, err = dst.Write(length[:]); err != nil {
				return err
			}
			if _, err = dst.Write(nonce); err != nil {
				return err
			}
			if _, err = dst.Write(sealed); err != nil {
				return err
			}
		}
		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			var trailer [12]byte
			copy(trailer[:4], "END2")
			binary.BigEndian.PutUint64(trailer[4:], totalRecords)
			_, err = dst.Write(trailer[:])
			return err
		}
	}
}

// DecryptReaderTo verifies each encrypted record before writing plaintext.
func DecryptReaderTo(dst io.Writer, src io.Reader, key []byte, recordSize int) error {
	if recordSize < 1 || recordSize > 1<<20 {
		return fmt.Errorf("record size must be between 1 and 1 MiB")
	}
	aead, err := cipherFor(key)
	if err != nil {
		return err
	}
	var magic [4]byte
	if _, err := io.ReadFull(src, magic[:]); err != nil || string(magic[:]) != "GSE2" {
		return fmt.Errorf("invalid encrypted stream")
	}
	var totalRecords uint64
	for {
		var length [4]byte
		_, err = io.ReadFull(src, length[:])
		if err == io.EOF {
			return fmt.Errorf("missing encrypted stream trailer")
		}
		if err != nil {
			return fmt.Errorf("truncated encrypted record")
		}
		if string(length[:]) == "END2" {
			var expected [8]byte
			if _, err = io.ReadFull(src, expected[:]); err != nil {
				return fmt.Errorf("truncated encrypted stream trailer")
			}
			if binary.BigEndian.Uint64(expected[:]) != totalRecords {
				return fmt.Errorf("encrypted record count mismatch")
			}
			var extra [1]byte
			if n, x := io.ReadFull(src, extra[:]); n != 0 || x != io.EOF {
				return fmt.Errorf("unexpected data after encrypted stream trailer")
			}
			return nil
		}
		recordLen := int(binary.BigEndian.Uint32(length[:]))
		if recordLen < 1 || recordLen > recordSize {
			return fmt.Errorf("invalid encrypted record size")
		}
		var nonce [12]byte
		_, err = io.ReadFull(src, nonce[:])
		if err == io.EOF {
			return fmt.Errorf("missing encrypted stream trailer")
		}
		if err != nil {
			return fmt.Errorf("truncated encrypted record")
		}
		sealed := make([]byte, recordLen+aead.Overhead())
		n, readErr := io.ReadFull(src, sealed)
		if readErr != nil {
			return fmt.Errorf("truncated encrypted record")
		}
		if n != recordLen+aead.Overhead() {
			return fmt.Errorf("truncated encrypted record")
		}
		totalRecords++
		plain, openErr := aead.Open(nil, nonce[:], sealed[:n], nil)
		if openErr != nil {
			return fmt.Errorf("encrypted record authentication failed")
		}
		if _, err = dst.Write(plain); err != nil {
			return err
		}
	}
}
