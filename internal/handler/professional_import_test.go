package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProfessionalImportHTTPRejectsUntrustedCallersBeforeStorage(t *testing.T) {
	handler := NewProfessionalImportHandler(nil)
	for _, test := range []struct{ name, remote, service, user string }{{"external", "203.0.113.1:1234", "vihi-admin-service", ""}, {"missing service", "127.0.0.1:1234", "", ""}, {"wrong service", "127.0.0.1:1234", "gateway", ""}, {"gateway identity", "127.0.0.1:1234", "vihi-admin-service", "someone"}} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/internal/professional-imports/prepare", strings.NewReader(`{}`))
			req.RemoteAddr = test.remote
			req.Header.Set("X-Service-Name", test.service)
			req.Header.Set("X-User-ID", test.user)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			require.Equal(t, 403, w.Code)
		})
	}
}
