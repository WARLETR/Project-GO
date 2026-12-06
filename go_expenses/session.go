package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Session struct {
	UserId  int
	Expires time.Time
}

var sessions = make(map[string]Session)
var sessionsMu sync.Mutex
var sessionKey []byte

func signToken(token string) string {
	mac := hmac.New(sha256.New, sessionKey)
	mac.Write([]byte(token))
	return hex.EncodeToString(mac.Sum(nil))
}

// В cookie отправляем токен вместе с его подписью
func newSession(userId int) (string, time.Time) {
	token := uuid.NewString()
	now := time.Now()
	expires := now.Add(24 * time.Hour)

	sessionsMu.Lock()
	for id, session := range sessions {
		if !now.Before(session.Expires) {
			delete(sessions, id)
		}
	}
	sessions[token] = Session{UserId: userId, Expires: expires}
	sessionsMu.Unlock()

	return token + "." + signToken(token), expires
}

func readToken(value string) (string, bool) {
	token, signature, ok := strings.Cut(value, ".")
	if !ok || token == "" {
		return "", false
	}
	return token, hmac.Equal([]byte(signature), []byte(signToken(token)))
}

// Проверяем подпись и срок действия сессии
func sessionUser(value string) (int, bool) {
	token, ok := readToken(value)
	if !ok {
		return 0, false
	}

	sessionsMu.Lock()
	defer sessionsMu.Unlock()

	session, ok := sessions[token]
	if !ok {
		return 0, false
	}
	if !time.Now().Before(session.Expires) {
		delete(sessions, token)
		return 0, false
	}
	return session.UserId, true
}

func removeSession(value string) {
	token, ok := readToken(value)
	if ok {
		sessionsMu.Lock()
		delete(sessions, token)
		sessionsMu.Unlock()
	}
}
