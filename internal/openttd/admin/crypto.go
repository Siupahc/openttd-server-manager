package admin

import (
	"crypto/ecdh"
	"crypto/rand"
	"fmt"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/chacha20"
	"golang.org/x/crypto/chacha20poly1305"
)

// This file is the client side of OpenTTD's X25519 password authenticated key
// exchange (X25519PAKEClientHandler in src/network/network_crypto.cpp) and of
// the encryption that follows it. OpenTTD uses Monocypher; the equivalences
// with the Go primitives are noted where they are used and are pinned by test
// vectors generated with OpenTTD's copy of Monocypher.

const (
	keyLen     = 32 // X25519_KEY_SIZE
	nonceLen   = 24 // X25519_NONCE_SIZE
	macLen     = 16 // X25519_MAC_SIZE
	messageLen = 8  // X25519_KEY_EXCHANGE_MESSAGE_SIZE

	authResponseLen = keyLen + macLen + messageLen
)

// authChallenge is the content of SERVER_AUTH_REQUEST after the method byte.
type authChallenge struct {
	serverKey [keyLen]byte
	nonce     [nonceLen]byte
}

// sessionKeys are the two keys derived from the key exchange.
type sessionKeys struct {
	clientToServer [keyLen]byte
	serverToClient [keyLen]byte
}

// deriveKeys implements X25519DerivedKeys::Exchange:
//
//	BLAKE2b-512(shared secret || server public key || client public key || password)
//
// The first half encrypts client to server traffic, the second half server to
// client traffic.
func deriveKeys(shared, serverKey, clientKey []byte, password string) sessionKeys {
	input := make([]byte, 0, len(shared)+len(serverKey)+len(clientKey)+len(password))
	input = append(input, shared...)
	input = append(input, serverKey...)
	input = append(input, clientKey...)
	input = append(input, password...)
	sum := blake2b.Sum512(input)
	clear(input)

	var keys sessionKeys
	copy(keys.clientToServer[:], sum[:keyLen])
	copy(keys.serverToClient[:], sum[keyLen:])
	clear(sum[:])
	return keys
}

// answerChallenge answers a PAKE challenge with a fresh key pair.
func answerChallenge(challenge authChallenge, password string) ([]byte, sessionKeys, error) {
	secret, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, sessionKeys{}, fmt.Errorf("generate X25519 key: %w", err)
	}
	var message [messageLen]byte
	if _, err := rand.Read(message[:]); err != nil {
		return nil, sessionKeys{}, fmt.Errorf("generate authentication message: %w", err)
	}
	return buildAuthResponse(secret, message, challenge, password)
}

// buildAuthResponse is the deterministic part of answerChallenge. It returns
// the payload of ADMIN_AUTH_RESPONSE:
//
//	client public key [32] | mac [16] | encrypted message [8]
//
// The message is arbitrary; being able to encrypt it with the key that depends
// on the password is the proof. It is sealed with XChaCha20-Poly1305
// (Monocypher's crypto_aead_lock) using the client to server key, the nonce of
// the challenge and our public key as additional data.
func buildAuthResponse(secret *ecdh.PrivateKey, message [messageLen]byte, challenge authChallenge, password string) ([]byte, sessionKeys, error) {
	serverKey, err := ecdh.X25519().NewPublicKey(challenge.serverKey[:])
	if err != nil {
		return nil, sessionKeys{}, fmt.Errorf("%w: invalid server public key: %w", ErrProtocol, err)
	}
	// ECDH rejects an all-zero shared secret, like OpenTTD does.
	shared, err := secret.ECDH(serverKey)
	if err != nil {
		return nil, sessionKeys{}, fmt.Errorf("%w: key exchange: %w", ErrProtocol, err)
	}
	clientKey := secret.PublicKey().Bytes()
	keys := deriveKeys(shared, challenge.serverKey[:], clientKey, password)
	clear(shared)

	aead, err := chacha20poly1305.NewX(keys.clientToServer[:])
	if err != nil {
		return nil, sessionKeys{}, fmt.Errorf("create authentication cipher: %w", err)
	}
	sealed := aead.Seal(nil, challenge.nonce[:], message[:], clientKey)

	response := make([]byte, 0, authResponseLen)
	response = append(response, clientKey...)
	response = append(response, sealed[messageLen:]...) // mac
	response = append(response, sealed[:messageLen]...) // encrypted message
	return response, keys, nil
}

// sessionCipher encrypts or decrypts one direction of an established session.
//
// OpenTTD keeps a Monocypher incremental AEAD context per direction
// (crypto_aead_init_x, then crypto_aead_write/read for every packet). That is
// not plain XChaCha20-Poly1305 with a counter nonce: the context derives a
// subkey once with HChaCha20, and every message then
//
//  1. is sealed exactly like RFC 8439 ChaCha20-Poly1305 with the current key,
//     a nonce of 4 zero bytes followed by nonce[16:24], and no additional data;
//  2. replaces the key with bytes 32..64 of keystream block 0.
//
// Both peers therefore have to process every packet exactly once and in order.
// A sessionCipher is not safe for concurrent use.
type sessionCipher struct {
	key   [keyLen]byte
	nonce [chacha20poly1305.NonceSize]byte
}

// newSessionCipher mirrors crypto_aead_init_x. The nonce is the one from
// SERVER_ENABLE_ENCRYPTION; both directions share it and differ in the key.
func newSessionCipher(key [keyLen]byte, nonce [nonceLen]byte) (*sessionCipher, error) {
	subkey, err := chacha20.HChaCha20(key[:], nonce[:16])
	if err != nil {
		return nil, fmt.Errorf("derive session subkey: %w", err)
	}
	c := &sessionCipher{}
	copy(c.key[:], subkey)
	clear(subkey)
	copy(c.nonce[4:], nonce[16:])
	return c, nil
}

// nextKey returns the key that replaces the current one after a message.
func (c *sessionCipher) nextKey() ([keyLen]byte, error) {
	var next [keyLen]byte
	stream, err := chacha20.NewUnauthenticatedCipher(c.key[:], c.nonce[:])
	if err != nil {
		return next, fmt.Errorf("create rekeying cipher: %w", err)
	}
	var block [64]byte
	stream.XORKeyStream(block[:], block[:])
	copy(next[:], block[keyLen:])
	clear(block[:])
	return next, nil
}

// seal encrypts the next message of this direction.
func (c *sessionCipher) seal(plaintext []byte) (mac [macLen]byte, ciphertext []byte, err error) {
	aead, err := chacha20poly1305.New(c.key[:])
	if err != nil {
		return mac, nil, fmt.Errorf("create packet cipher: %w", err)
	}
	next, err := c.nextKey()
	if err != nil {
		return mac, nil, err
	}
	sealed := aead.Seal(nil, c.nonce[:], plaintext, nil)
	c.key = next
	copy(mac[:], sealed[len(plaintext):])
	return mac, sealed[:len(plaintext)], nil
}

// open decrypts the next message of this direction. The state only advances
// when the message is authentic.
func (c *sessionCipher) open(mac, ciphertext []byte) ([]byte, error) {
	aead, err := chacha20poly1305.New(c.key[:])
	if err != nil {
		return nil, fmt.Errorf("create packet cipher: %w", err)
	}
	next, err := c.nextKey()
	if err != nil {
		return nil, err
	}
	sealed := make([]byte, 0, len(ciphertext)+len(mac))
	sealed = append(sealed, ciphertext...)
	sealed = append(sealed, mac...)
	plaintext, err := aead.Open(nil, c.nonce[:], sealed, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: packet decryption failed: %w", ErrProtocol, err)
	}
	c.key = next
	return plaintext, nil
}
