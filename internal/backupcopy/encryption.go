// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"bytes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

const envelopeMagic = "AVMS3E01"
const envelopeBytes = len(envelopeMagic) + chacha20poly1305.NonceSizeX + chacha20poly1305.Overhead

func (t Target) objectPrefix() string {
	if t.ClientKeyID == "" {
		return t.Prefix
	}
	return t.Prefix + "/sealed-v1/" + t.ClientKeyID
}

func objectCipher(fingerprint, key string) (cipher.AEAD, error) {
	raw, err := hex.DecodeString(key)
	defer clear(raw)
	sum := sha256.Sum256(raw)
	if err != nil || len(raw) != chacha20poly1305.KeySize || subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(fingerprint)) != 1 {
		return nil, errors.New("Enter the recovery key matching the saved fingerprint.")
	}
	return chacha20poly1305.NewX(raw)
}

func (s *S3) sealObject(name string, data []byte) ([]byte, error) {
	a, err := objectCipher(s.target.ClientKeyID, s.credentials.RecoveryKey)
	if err != nil {
		return nil, err
	}
	header := make([]byte, len(envelopeMagic)+a.NonceSize(), len(data)+envelopeBytes)
	copy(header, envelopeMagic)
	nonce := header[len(envelopeMagic):]
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return a.Seal(header, nonce, data, []byte(envelopeMagic+"/"+name)), nil
}

func (s *S3) decryptObject(name string, r io.Reader) (io.ReadCloser, error) {
	a, err := objectCipher(s.target.ClientKeyID, s.credentials.RecoveryKey)
	if err != nil {
		return nil, err
	}
	blob, err := io.ReadAll(io.LimitReader(r, int64(ChunkBytes+envelopeBytes+1)))
	if err != nil {
		return nil, err
	}
	if len(blob) < envelopeBytes || len(blob) > ChunkBytes+envelopeBytes || string(blob[:len(envelopeMagic)]) != envelopeMagic {
		return nil, errors.New("Invalid encrypted backup object.")
	}
	nonceEnd := len(envelopeMagic) + a.NonceSize()
	plaintext, err := a.Open(blob[nonceEnd:nonceEnd], blob[len(envelopeMagic):nonceEnd], blob[nonceEnd:], []byte(envelopeMagic+"/"+name))
	if err != nil {
		return nil, errors.New("Encrypted backup object authentication failed.")
	}
	return io.NopCloser(bytes.NewReader(plaintext)), nil
}
