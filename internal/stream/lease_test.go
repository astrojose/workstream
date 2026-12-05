package stream

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/astrojose/workstream/internal/apperr"
)

func TestConcurrentClaims(t *testing.T) {
	for i := 0; i < 10; i++ {
		m := Manager{Root: t.TempDir()}
		result, err := m.New(context.Background(), NewOptions{Name: "test"})
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		claims := make(chan error, 2)
		for _, owner := range []string{"agent:first", "agent:second"} {
			go func() {
				<-start
				_, err := m.Claim("test", owner, "testing", false)
				claims <- err
			}()
		}
		close(start)
		succeeded, conflicted := 0, 0
		for range 2 {
			err := <-claims
			if err == nil {
				succeeded++
			} else if apperr.From(err).Code == apperr.Lease {
				conflicted++
			} else {
				t.Fatal(err)
			}
		}
		if succeeded != 1 || conflicted != 1 {
			t.Fatalf("claim winners=%d conflicts=%d for %s", succeeded, conflicted, filepath.Base(result.Path))
		}
	}
}
