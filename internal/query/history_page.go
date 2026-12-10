package query

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

const (
	historyDateLayout   = "2006-01-02"
	minHistoryDate      = "0001-01-01"
	maxHistoryDate      = "9999-12-31"
	defaultHistoryLimit = 20
	maxHistoryLimit     = 100
	maxHistoryIDKey     = "99999999999999999999"
)

type historyPage struct {
	from  string
	to    string
	limit int32
	after string
}

type historyKeys struct {
	first string
	last  string
	valid func(string) bool
}

type historyCursor struct {
	PublicID string `json:"vehicle"`
	From     string `json:"from"`
	To       string `json:"to"`
	SortKey  string `json:"key"`
}

func parseHistoryPage(publicID string, query map[string]string, keysFor func(historyPage) historyKeys) (historyPage, historyKeys, string) {
	page := historyPage{from: minHistoryDate, to: maxHistoryDate, limit: defaultHistoryLimit}
	if from, exists := query["from"]; exists {
		page.from = from
	}
	if to, exists := query["to"]; exists {
		page.to = to
	}
	if !validHistoryDate(page.from) || !validHistoryDate(page.to) || page.from > page.to {
		return historyPage{}, historyKeys{}, "INVALID_DATE_RANGE"
	}

	if raw, exists := query["limit"]; exists {
		limit, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || limit < 1 || limit > maxHistoryLimit {
			return historyPage{}, historyKeys{}, "INVALID_LIMIT"
		}
		page.limit = int32(limit)
	}

	keys := keysFor(page)
	if token, exists := query["nextToken"]; exists {
		var cursor historyCursor
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || json.Unmarshal(raw, &cursor) != nil ||
			cursor.PublicID != publicID || cursor.From != page.from || cursor.To != page.to ||
			!keys.contains(cursor.SortKey) {
			return historyPage{}, historyKeys{}, "INVALID_NEXT_TOKEN"
		}
		page.after = cursor.SortKey
	}
	return page, keys, ""
}

func (p historyPage) nextToken(publicID, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	raw, err := json.Marshal(historyCursor{PublicID: publicID, From: p.from, To: p.to, SortKey: key})
	return base64.RawURLEncoding.EncodeToString(raw), err
}

func (k historyKeys) contains(key string) bool {
	return key >= k.first && key <= k.last && k.valid(key)
}

func validHistoryDate(value string) bool {
	date, err := time.Parse(historyDateLayout, value)
	return err == nil && date.Year() > 0 && date.Format(historyDateLayout) == value
}

func validHistoryKeyID(value string) bool {
	return len(value) == len(maxHistoryIDKey) &&
		strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) == -1
}
