package output

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"github.com/astrojose/workstream/internal/apperr"
)

func TestEnvelope(t *testing.T) {
	for _, tc := range []struct {
		code apperr.Code
		exit int
	}{
		{"", 0}, {apperr.Git, 1}, {apperr.Internal, 1}, {apperr.Invalid, 2}, {apperr.Missing, 3},
		{apperr.Exists, 4}, {apperr.Lease, 5}, {apperr.Dirty, 6},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			var out bytes.Buffer
			var failure *apperr.Error
			if tc.exit != 0 {
				failure = apperr.New(tc.code, "test failure")
				if failure.ExitCode() != tc.exit {
					t.Fatalf("%s maps to exit %d, expected %d", tc.code, failure.ExitCode(), tc.exit)
				}
			}
			if err := JSON(&out, "status", []string{}, failure); err != nil {
				t.Fatal(err)
			}
			decoder := json.NewDecoder(&out)
			var env Envelope
			if err := decoder.Decode(&env); err != nil {
				t.Fatal(err)
			}
			if err := decoder.Decode(new(any)); err != io.EOF {
				t.Fatalf("unexpected output after envelope: %v", err)
			}
			if env.Command != "status" || env.OK != (tc.exit == 0) {
				t.Fatalf("invalid envelope %+v", env)
			}
			if tc.exit == 0 && (env.Data == nil || env.Error != nil) {
				t.Fatalf("invalid success %+v", env)
			}
			if tc.exit != 0 && (env.Data != nil || env.Error == nil || env.Error.Code != tc.code) {
				t.Fatalf("invalid failure %+v", env)
			}
		})
	}
}
