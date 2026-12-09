package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
)

const (
	reportDateLayout    = "2006-01-02"
	reportSortKeyPrefix = "REPORT#"
	minReportDate       = "0001-01-01"
	maxReportDate       = "9999-12-31"
	defaultReportLimit  = 20
	maxReportLimit      = 100
)

type reportPage struct {
	from  string
	to    string
	limit int32
	after string
}

type reportCursor struct {
	PublicID string `json:"vehicle"`
	From     string `json:"from"`
	To       string `json:"to"`
	SortKey  string `json:"key"`
}

type scoreReportResponse struct {
	ReportID   string         `json:"reportId" dynamodbav:"reportId"`
	ReportDate string         `json:"reportDate" dynamodbav:"reportDate"`
	Score      *json.Number   `json:"score" dynamodbav:"score"`
	Today      *drivingTotals `json:"today,omitempty" dynamodbav:"today"`
	Window     *drivingTotals `json:"window,omitempty" dynamodbav:"window"`
}

func (h handler) listScoreReports(ctx context.Context, sub, publicID string, query map[string]string) events.APIGatewayV2HTTPResponse {
	page, code := parseReportPage(publicID, query)
	if code != "" {
		return errorResponse(http.StatusBadRequest, code)
	}

	items, nextKey, err := h.store.scoreReports(ctx, sub, publicID, page)
	switch {
	case errors.Is(err, errVehicleNotLinked):
		return errorResponse(http.StatusNotFound, "VEHICLE_NOT_FOUND")
	case err != nil:
		return internalError(ctx, err)
	}

	reports := make([]scoreReportResponse, 0, len(items))
	for _, item := range items {
		var report scoreReportResponse
		if err := attributevalue.UnmarshalMap(item, &report); err != nil {
			return internalError(ctx, err)
		}
		if report.ReportID == "" || !validReportDate(report.ReportDate) {
			return internalError(ctx, errors.New("score report has a missing reportId or invalid reportDate"))
		}
		reports = append(reports, report)
	}

	var nextToken string
	if nextKey != "" {
		cursor, err := json.Marshal(reportCursor{PublicID: publicID, From: page.from, To: page.to, SortKey: nextKey})
		if err != nil {
			return internalError(ctx, err)
		}
		nextToken = base64.RawURLEncoding.EncodeToString(cursor)
	}
	return jsonResponse(http.StatusOK, struct {
		Reports   []scoreReportResponse `json:"reports"`
		NextToken string                `json:"nextToken,omitempty"`
	}{Reports: reports, NextToken: nextToken})
}

func parseReportPage(publicID string, query map[string]string) (reportPage, string) {
	page := reportPage{from: minReportDate, to: maxReportDate, limit: defaultReportLimit}
	if from, exists := query["from"]; exists {
		page.from = from
	}
	if to, exists := query["to"]; exists {
		page.to = to
	}
	if !validReportDate(page.from) || !validReportDate(page.to) || page.from > page.to {
		return reportPage{}, "INVALID_DATE_RANGE"
	}

	if raw, exists := query["limit"]; exists {
		limit, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || limit < 1 || limit > maxReportLimit {
			return reportPage{}, "INVALID_LIMIT"
		}
		page.limit = int32(limit)
	}

	if token, exists := query["nextToken"]; exists {
		var cursor reportCursor
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || json.Unmarshal(raw, &cursor) != nil ||
			cursor.PublicID != publicID || cursor.From != page.from || cursor.To != page.to ||
			!page.containsSortKey(cursor.SortKey) {
			return reportPage{}, "INVALID_NEXT_TOKEN"
		}
		page.after = cursor.SortKey
	}
	return page, ""
}

func validReportDate(value string) bool {
	date, err := time.Parse(reportDateLayout, value)
	return err == nil && date.Year() > 0 && date.Format(reportDateLayout) == value
}

func (p reportPage) firstSortKey() string {
	return reportSortKeyPrefix + p.from + "#"
}

func (p reportPage) lastSortKey() string {
	// Include every zero-padded numeric report ID on the upper date.
	return reportSortKeyPrefix + p.to + "#99999999999999999999"
}

func (p reportPage) containsSortKey(key string) bool {
	reportKey, ok := strings.CutPrefix(key, reportSortKeyPrefix)
	date, id, hasID := strings.Cut(reportKey, "#")
	return ok && hasID && validReportDate(date) && date >= p.from && date <= p.to &&
		len(id) == 20 && strings.IndexFunc(id, func(r rune) bool { return r < '0' || r > '9' }) == -1
}
