package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters: the OWASP minimum (19 MiB, 2 iterations, 1 thread), sized for the
// single-core Raspberry Pi 1 that hosts the service (spec section 6.1).
const (
	argonMemoryKiB  = 19 * 1024
	argonIterations = 2
	argonThreads    = 1
	argonKeyLen     = 32
	argonSaltLen    = 16
)

// hashPassword returns a PHC-format Argon2id hash.
func hashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonIterations, argonMemoryKiB, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemoryKiB, argonIterations, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

var phcPattern = regexp.MustCompile(`^\$argon2id\$v=(\d+)\$m=(\d+),t=(\d+),p=(\d+)\$([A-Za-z0-9+/]+)\$([A-Za-z0-9+/]+)$`)

// verifyPassword checks a password against a PHC Argon2id hash using the hash's own parameters.
func verifyPassword(password, encoded string) bool {
	m := phcPattern.FindStringSubmatch(encoded)
	if m == nil {
		return false
	}
	version, _ := strconv.Atoi(m[1])
	memory, _ := strconv.ParseUint(m[2], 10, 32)
	iterations, _ := strconv.ParseUint(m[3], 10, 32)
	threads, _ := strconv.ParseUint(m[4], 10, 8)
	salt, err1 := base64.RawStdEncoding.DecodeString(m[5])
	want, err2 := base64.RawStdEncoding.DecodeString(m[6])
	if version != argon2.Version || err1 != nil || err2 != nil || threads == 0 {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, uint32(iterations), uint32(memory), uint8(threads), uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyPasswordHash is verified for unknown accounts so that sign-in timing does not reveal
// whether an email is registered.
var dummyPasswordHash = func() string {
	h, err := hashPassword("pi-stream-dummy-password")
	if err != nil {
		panic(err)
	}
	return h
}()

// newSecret returns a prefixed 256-bit random secret (machine credentials, refresh tokens).
func newSecret(prefix string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// hashSecret hashes a high-entropy secret for storage.
func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// newUUID returns a random (version 4) UUID.
func newUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func isUUID(s string) bool { return uuidPattern.MatchString(s) }

// turnCredentials implements the TURN REST API scheme used by coturn's use-auth-secret:
// username = "<expiry unix time>:<subject>", credential = base64(HMAC-SHA1(secret, username)).
func turnCredentials(secret, subject string, now time.Time, ttl time.Duration) (string, string) {
	username := strconv.FormatInt(now.Add(ttl).Unix(), 10) + ":" + subject
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(username))
	return username, base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// validEmail is a deliberately simple check; the address is not verified by mail.
func validEmail(email string) bool {
	if len(email) < 3 || len(email) > 254 || strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	at := strings.LastIndexByte(email, '@')
	return at > 0 && at < len(email)-1 && strings.Contains(email[at+1:], ".")
}

const (
	minPasswordLength = 10
	maxPasswordLength = 256
	maxNameLength     = 64
)

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("name is empty")
	}
	if len([]rune(name)) > maxNameLength {
		return "", fmt.Errorf("name is longer than %d characters", maxNameLength)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("name contains control characters")
		}
	}
	return name, nil
}

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

func logf(format string, args ...any) { log.Printf(format, args...) }
