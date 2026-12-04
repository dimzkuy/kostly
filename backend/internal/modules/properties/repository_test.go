package properties

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestFacilityIDStrings_SingleAndMultiple(t *testing.T) {
	id1 := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	id2 := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	id3 := uuid.MustParse("33333333-3333-3333-3333-333333333333")

	tests := []struct {
		name string
		ids  []uuid.UUID
		want []string
	}{
		{
			name: "single facility id",
			ids:  []uuid.UUID{id1},
			want: []string{id1.String()},
		},
		{
			name: "multiple facility ids",
			ids:  []uuid.UUID{id1, id2, id3},
			want: []string{id1.String(), id2.String(), id3.String()},
		},
	}

	m := pgtype.NewMap()

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := facilityIDStrings(tc.ids)
			if len(got) != len(tc.want) {
				t.Fatalf("len(facilityIDStrings) = %d, want %d", len(got), len(tc.want))
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("facilityIDStrings[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}

			// Regression check for pgx.QueryExecModeExec where parameter OID is 0 (unknown)
			// and pgx must encode the argument in text format.
			buf, err := m.Encode(0, pgtype.TextFormatCode, got, nil)
			if err != nil {
				t.Fatalf("pgtype.Map.Encode(0, TextFormatCode, []string) failed: %v", err)
			}
			if len(buf) == 0 {
				t.Fatalf("expected non-empty encoded buffer for %v", got)
			}
		})
	}
}
