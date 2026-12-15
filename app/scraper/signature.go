package scraper

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

const MaxWebhookSkew = 5 * time.Minute

func SignWebhook(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func VerifyWebhook(secret, timestampHeader, sigHeader string, body []byte, now time.Time) bool {
	trimmedSecret := strings.TrimSpace(secret)
	tsStr := strings.TrimSpace(timestampHeader)
	sig := strings.TrimSpace(sigHeader)
	if trimmedSecret == "" || tsStr == "" || sig == "" {
		return false
	}

	unixSec, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return false
	}
	delta := now.UTC().Sub(time.Unix(unixSec, 0).UTC())
	if delta < -MaxWebhookSkew || delta > MaxWebhookSkew {
		return false
	}

	expected := SignWebhook(trimmedSecret, tsStr, body)
	return hmac.Equal([]byte(expected), []byte(sig))
}
