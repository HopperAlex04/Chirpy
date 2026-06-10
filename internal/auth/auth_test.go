package auth

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCreateJWT(t *testing.T) {
	out_string, err := MakeJWT(uuid.Max, "a", time.Hour)

	if out_string == "" || err != nil {
		t.Error(out_string, err)
	}
}
