package api

import (
	"testing"

	"github.com/samirahafezi/corkboard/api/internal/dbtest"
)

// The sign-in tests use a real database.
func TestMain(m *testing.M) { dbtest.Main(m) }
