package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gopherdebt/models"
)

// Bad payloads fail in bindReorderGroups, before any DB access, so a nil DB is safe. Registering
// PUT /groups/:id too proves /groups/order reaches ReorderGroups, not UpdateGroup.
func TestReorderGroups_BadPayloads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewGroupHandler(nil)
	r := gin.New()
	r.PUT("/groups/order", h.ReorderGroups)
	r.PUT("/groups/:id", h.UpdateGroup)

	cases := []struct{ body, want_error string }{
		{`not json`, "Invalid request"},
		{`{}`, "Invalid request"},
		{`{"group_ids":[]}`, "Invalid request"},
		{`{"group_ids":[0]}`, "Invalid request"},
		{`{"group_ids":[3,-1]}`, "Invalid request"},
		{`{"group_ids":[2,5,2]}`, "Each group may appear only once"},
		{`{"group_ids":[` + strings.Repeat("1,", 500) + `1]}`, "Invalid request"},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest("PUT", "/groups/order", bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		var resp models.APIResponse
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if w.Code != http.StatusBadRequest || !strings.Contains(resp.Error, tc.want_error) {
			t.Errorf("%.40s: expected 400 %q, got %d %q", tc.body, tc.want_error, w.Code, resp.Error)
		}
	}
}

func TestBindReorderGroups_Valid(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.PUT("/groups/order", func(c *gin.Context) {
		req, ok := bindReorderGroups(c)
		if !ok {
			return
		}
		c.JSON(http.StatusOK, req)
	})
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("PUT", "/groups/order", bytes.NewBufferString(`{"group_ids":[7,3,9]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"group_ids":[7,3,9]`) {
		t.Fatalf("expected 200 with the ids in order, got %d %s", w.Code, w.Body.String())
	}
}
