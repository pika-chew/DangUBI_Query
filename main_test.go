package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/aws/aws-lambda-go/events"
)

func TestHandle(t *testing.T) {
	tests := []struct {
		name           string
		requestContext string
		status         int
		body           string
	}{
		{"missing authorizer", `{}`, http.StatusUnauthorized, `{"code":"UNAUTHORIZED"}`},
		{"missing JWT", `{"authorizer":{}}`, http.StatusUnauthorized, `{"code":"UNAUTHORIZED"}`},
		{"missing sub", `{"authorizer":{"jwt":{"claims":{}}}}`, http.StatusUnauthorized, `{"code":"UNAUTHORIZED"}`},
		{"blank sub", `{"authorizer":{"jwt":{"claims":{"sub":" "}}}}`, http.StatusUnauthorized, `{"code":"UNAUTHORIZED"}`},
		{"valid sub", `{"authorizer":{"jwt":{"claims":{"sub":"customer-1"}}}}`, http.StatusNotImplemented, `{"code":"NOT_IMPLEMENTED"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var request events.APIGatewayV2HTTPRequest
			event := `{"version":"2.0","requestContext":` + tt.requestContext + `}`
			if err := json.Unmarshal([]byte(event), &request); err != nil {
				t.Fatal(err)
			}

			response, err := handle(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != tt.status || response.Body != tt.body || response.Headers["Content-Type"] != "application/json" {
				t.Fatalf("got %+v, want status %d and JSON body %s", response, tt.status, tt.body)
			}
		})
	}
}
