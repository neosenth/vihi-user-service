package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"vihi-user-service/internal/repository"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/errutil"
)

type prepareImportJSON struct {
	InstagramHandle  string    `json:"instagramHandle"`
	Username         string    `json:"username"`
	ClaimPhone       string    `json:"claimPhone"`
	FirstName        string    `json:"firstName"`
	LastName         string    `json:"lastName"`
	Bio              string    `json:"bio"`
	ConsentReference string    `json:"consentReference"`
	StaffID          uuid.UUID `json:"staffId"`
}

// NewProfessionalImportHandler serves the local administrative HTTP contract.
// Only loopback calls from admin-service are accepted, following the
// single-container trust boundary. No public app SDK is required.
func NewProfessionalImportHandler(svc *service.UserService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		fail := func(status int, message string) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"message": message})
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || !ip.IsLoopback() || r.Header.Get("X-Service-Name") != "vihi-admin-service" || r.Header.Get("X-User-ID") != "" || r.Header.Get("X-Authenticated") != "" {
			fail(403, "internal admin service required")
			return
		}
		if r.Method != "POST" {
			w.Header().Set("Allow", "POST")
			fail(405, "POST required")
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		dec.DisallowUnknownFields()
		var id uuid.UUID
		created := false
		var account *repository.ProfessionalImportAccount
		switch r.URL.Path {
		case "/internal/professional-imports/prepare":
			var in prepareImportJSON
			if err = dec.Decode(&in); err != nil {
				fail(400, "invalid preparation payload")
				return
			}
			if err = dec.Decode(new(any)); err != io.EOF {
				fail(400, "single JSON value required")
				return
			}
			id, created, err = svc.PrepareProfessionalImport(r.Context(), repository.ProfessionalImportInput{Handle: in.InstagramHandle, Username: in.Username, ClaimPhone: in.ClaimPhone, FirstName: in.FirstName, LastName: in.LastName, Bio: in.Bio, ConsentReference: in.ConsentReference, StaffID: in.StaffID})
		case "/internal/professional-imports/resolve":
			var in struct {
				InstagramHandle string `json:"instagramHandle"`
			}
			if err = dec.Decode(&in); err != nil {
				fail(400, "invalid resolution payload")
				return
			}
			id, err = svc.GetProfessionalImport(r.Context(), in.InstagramHandle)
		case "/internal/professional-imports/account", "/internal/professional-imports/claim-phone":
			var in struct {
				UserID             uuid.UUID `json:"userId"`
				InstagramHandle    string    `json:"instagramHandle"`
				ClaimPhone         string    `json:"claimPhone"`
				ExpectedClaimPhone string    `json:"expectedClaimPhone"`
				StaffID            uuid.UUID `json:"staffId"`
			}
			if err = dec.Decode(&in); err != nil {
				fail(400, "invalid import account payload")
				return
			}
			if err = dec.Decode(new(any)); err != io.EOF {
				fail(400, "single JSON value required")
				return
			}
			if r.URL.Path == "/internal/professional-imports/account" {
				account, err = svc.LookupProfessionalImport(r.Context(), in.UserID, in.InstagramHandle)
			} else {
				account, err = svc.SetProfessionalImportClaimPhone(r.Context(), in.UserID, in.ExpectedClaimPhone, in.ClaimPhone, in.StaffID)
			}
		default:
			fail(404, "unknown import operation")
			return
		}
		if err != nil {
			status := 500
			if errors.Is(err, errutil.ErrAlreadyExists) {
				status = 409
			}
			if errors.Is(err, errutil.ErrNotFound) {
				status = 404
			}
			if connect.CodeOf(err) == connect.CodeInvalidArgument {
				status = 400
			}
			fail(status, "professional import unavailable or identity conflict")
			return
		}
		if account != nil {
			json.NewEncoder(w).Encode(account)
		} else {
			json.NewEncoder(w).Encode(map[string]any{"userId": id.String(), "created": created})
		}
	})
}
