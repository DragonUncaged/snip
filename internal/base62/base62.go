// Package base62 turns sequential database IDs into short, non-guessable
// codes. Sequential IDs alone leak volume ("how many links exist") and make
// enumeration trivial, so IDs are first passed through a bijective permutation
// of the keyspace [0, 62^7), then base62-encoded. The permutation is
// multiplication by a prime modulo 62^7; because the prime is coprime with
// 62^7, the mapping is invertible and collision-free without any coordination
// — the classic alternative to running a central "ticket server".
package base62

import (
	"errors"
	"strings"
)

const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// keyspace = 62^7 ≈ 3.5 trillion codes of at most 7 characters.
const keyspace uint64 = 62 * 62 * 62 * 62 * 62 * 62 * 62

// prime and primeInverse are multiplicative inverses modulo keyspace:
// (id * prime * primeInverse) % keyspace == id. Verified with
// python3: pow(186261965237, -1, 62**7) == 824587893789.
const (
	prime        uint64 = 186261965237
	primeInverse uint64 = 824587893789
)

var ErrInvalidCode = errors.New("invalid code")

// Encode maps a positive database ID to its public short code.
func Encode(id uint64) string {
	n := mulmod(id%keyspace, prime, keyspace)
	if n == 0 {
		return string(alphabet[0])
	}
	var b [7]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = alphabet[n%62]
		n /= 62
	}
	return string(b[i:])
}

// Decode maps a short code back to the database ID that produced it.
func Decode(code string) (uint64, error) {
	if code == "" || len(code) > 7 {
		return 0, ErrInvalidCode
	}
	var n uint64
	for _, c := range []byte(code) {
		idx := strings.IndexByte(alphabet, c)
		if idx < 0 {
			return 0, ErrInvalidCode
		}
		n = n*62 + uint64(idx)
	}
	// Modular multiplication without overflow: keyspace fits in 42 bits but
	// n*primeInverse can exceed 64 bits, so use 128-bit style split.
	return mulmod(n, primeInverse, keyspace), nil
}

// mulmod computes (a*b) % m without overflowing uint64.
func mulmod(a, b, m uint64) uint64 {
	var result uint64
	a %= m
	for b > 0 {
		if b&1 == 1 {
			result = (result + a) % m
		}
		a = (a * 2) % m
		b >>= 1
	}
	return result
}
