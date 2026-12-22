package application

import (
	"context"
	"errors"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type pageStore struct {
	ports.Store
	attempts int
	finish   error
}

func (s *pageStore) App(_ context.Context, _ domain.Scope, write bool, fn func(ports.AppTx) error) error {
	if !write {
		return domain.ErrForbidden
	}
	s.attempts++
	if err := fn(nil); err != nil {
		return err
	}
	if s.attempts == 2 {
		return s.finish
	}
	return nil
}

func TestRecoveryPagesStopAtLastConfirmedCommit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		finish error
		next   string
		want   error
	}{
		{"unknown", domain.ErrCommitUnknown, "b", domain.ErrCommitUnknown},
		{"rollback", domain.ErrUnavailable, "b", domain.ErrUnavailable},
		{"stalled", nil, "a", domain.ErrConflict},
		{"missing", nil, "", domain.ErrConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &pageStore{finish: tc.finish}
			scope, err := domain.AppScope("app")
			if err != nil {
				t.Fatal(err)
			}
			count := 4
			err = (&Service{Store: store}).Recovery().recoveryPages(t.Context(), scope, &count, func(_ ports.RecoveryPageTx, after string, page *domain.RecoveryBatch) error {
				switch store.attempts {
				case 1:
					if after != "" {
						t.Fatal("bad initial position")
					}
					*page = domain.RecoveryBatch{Scanned: 2, Changed: 1, After: "a"}
				case 2:
					if after != "a" {
						t.Fatal("cursor did not advance")
					}
					*page = domain.RecoveryBatch{Scanned: 2, Changed: 2, After: tc.next}
				default:
					t.Fatal("retried failed page")
				}
				return nil
			})
			if !errors.Is(err, tc.want) || store.attempts != 2 || count != 5 {
				t.Fatalf("attempts=%d count=%d err=%v", store.attempts, count, err)
			}
		})
	}
}
