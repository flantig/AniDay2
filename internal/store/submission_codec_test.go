package store

import (
	"errors"
	"testing"
)

// TestSubmissionUniqueErrMapsBothIndexes feeds real constraint errors from
// the two partial unique indexes, bypassing CreateSubmission's pre-checks, so
// the text matching is pinned to what the SQLite driver actually reports.
func TestSubmissionUniqueErrMapsBothIndexes(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	insert := func(user, sha, day string) error {
		_, err := db.sql.Exec(
			`INSERT INTO submissions (month, day, day_key, sha256, phash, width, height,
				submitter_id, submit_day, created_at, updated_at)
			VALUES (12, 8, '12-08', ?, '', 1, 1, ?, ?, '', '')`,
			sha, user, day,
		)
		return err
	}

	if err := insert("u1", "sha-a", "2026-12-08"); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cases := []struct {
		name           string
		user, sha, day string
		want           error
	}{
		{"same user and day", "u1", "sha-b", "2026-12-08", ErrDailyLimit},
		{"same pending day_key and sha", "u2", "sha-a", "", ErrDuplicatePending},
	}
	for _, tc := range cases {
		err := insert(tc.user, tc.sha, tc.day)
		if got := submissionUniqueErr(err); !errors.Is(got, tc.want) {
			t.Fatalf("%s: submissionUniqueErr(%v) = %v, want %v", tc.name, err, got, tc.want)
		}
	}

	if got := submissionUniqueErr(errors.New("disk I/O error")); got != nil {
		t.Fatalf("unrelated error mapped to %v", got)
	}
}
