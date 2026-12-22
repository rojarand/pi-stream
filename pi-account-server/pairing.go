package main

import (
	"crypto/rand"
	"math/big"
	"strings"
	"sync"
	"time"
)

const (
	pairingCodeLifetime = 10 * time.Minute
	pairingCodeLength   = 8
	// No 0/O, 1/I/L: codes are typed by hand.
	pairingAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
)

type pairingCode struct {
	accountID string
	expires   time.Time
}

// pairingCodes keeps single-use pairing codes in memory (spec section 6.3). A restart discards
// them; the user requests a new one.
type pairingCodes struct {
	mu    sync.Mutex
	codes map[string]pairingCode
	now   func() time.Time
}

func newPairingCodes(now func() time.Time) *pairingCodes {
	return &pairingCodes{codes: map[string]pairingCode{}, now: now}
}

// Create returns a new code in display form (XXXX-XXXX) and its expiry.
func (p *pairingCodes) Create(accountID string) (string, time.Time, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireLocked()
	for {
		var b strings.Builder
		for i := 0; i < pairingCodeLength; i++ {
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(pairingAlphabet))))
			if err != nil {
				return "", time.Time{}, err
			}
			b.WriteByte(pairingAlphabet[n.Int64()])
		}
		code := b.String()
		if _, taken := p.codes[code]; taken {
			continue
		}
		expires := p.now().Add(pairingCodeLifetime)
		p.codes[code] = pairingCode{accountID: accountID, expires: expires}
		return code[:4] + "-" + code[4:], expires, nil
	}
}

// Redeem consumes a code and returns the account it belongs to.
func (p *pairingCodes) Redeem(input string) (string, bool) {
	code := normalizePairingCode(input)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireLocked()
	c, ok := p.codes[code]
	if !ok {
		return "", false
	}
	delete(p.codes, code)
	return c.accountID, true
}

func (p *pairingCodes) expireLocked() {
	now := p.now()
	for code, c := range p.codes {
		if !now.Before(c.expires) {
			delete(p.codes, code)
		}
	}
}

func normalizePairingCode(input string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(input) {
		if r != '-' && r != ' ' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// rateLimiter is a fixed-window limiter keyed by client address (or any string).
type rateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	now     func() time.Time
	windows map[string]*rateWindow
}

type rateWindow struct {
	start time.Time
	count int
}

func newRateLimiter(limit int, window time.Duration, now func() time.Time) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, now: now, windows: map[string]*rateWindow{}}
}

// Allow records an attempt and reports whether it is within the limit.
func (l *rateLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.windows) > 10000 {
		for k, w := range l.windows {
			if now.Sub(w.start) >= l.window {
				delete(l.windows, k)
			}
		}
	}
	w, ok := l.windows[key]
	if !ok || now.Sub(w.start) >= l.window {
		w = &rateWindow{start: now}
		l.windows[key] = w
	}
	w.count++
	return w.count <= l.limit
}
