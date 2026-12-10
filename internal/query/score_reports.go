package query

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
)

type scoreReportResponse struct {
	ReportID   string         `json:"reportId" dynamodbav:"reportId"`
	ReportDate string         `json:"reportDate" dynamodbav:"reportDate"`
	Score      *json.Number   `json:"score" dynamodbav:"score"`
	Today      *drivingTotals `json:"today,omitempty" dynamodbav:"today"`
	Window     *drivingTotals `json:"window,omitempty" dynamodbav:"window"`
}

func (h Handler) listScoreReports(ctx context.Context, sub, publicID string, query map[string]string) events.APIGatewayV2HTTPResponse {
	page, keys, code := parseHistoryPage(publicID, query, reportHistoryKeys)
	if code != "" {
		return errorResponse(http.StatusBadRequest, code)
	}

	items, nextKey, err := h.store.history(ctx, sub, publicID, page, keys)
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
		if report.ReportID == "" || !validHistoryDate(report.ReportDate) {
			return internalError(ctx, errors.New("score report has a missing reportId or invalid reportDate"))
		}
		reports = append(reports, report)
	}

	nextToken, err := page.nextToken(publicID, nextKey)
	if err != nil {
		return internalError(ctx, err)
	}
	return jsonResponse(http.StatusOK, struct {
		Reports   []scoreReportResponse `json:"reports"`
		NextToken string                `json:"nextToken,omitempty"`
	}{Reports: reports, NextToken: nextToken})
}

func reportHistoryKeys(page historyPage) historyKeys {
	const prefix = "REPORT#"
	return historyKeys{
		first: prefix + page.from + "#",
		last:  prefix + page.to + "#" + maxHistoryIDKey,
		valid: func(key string) bool {
			report, ok := strings.CutPrefix(key, prefix)
			date, id, hasID := strings.Cut(report, "#")
			return ok && hasID && validHistoryDate(date) && validHistoryKeyID(id)
		},
	}
}
