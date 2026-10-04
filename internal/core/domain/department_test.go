package domain

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateDepartmentCode(t *testing.T) {
	for _, ok := range []string{"ENGINEERING", "OPS", "retired-pg05", "crt_con03", "A", strings.Repeat("A", MaxDepartmentCodeLen)} {
		assert.NoError(t, ValidateDepartmentCode(ok), ok)
	}
	for _, bad := range []string{"", " ENG", "ENG ", "E NG", "-ENG", "_ENG", "ENG\x00", "ENGÉ", strings.Repeat("A", MaxDepartmentCodeLen+1)} {
		err := ValidateDepartmentCode(bad)
		require.Error(t, err, "%q", bad)
		assert.True(t, errors.Is(err, ErrValidation), "%q", bad)
	}
}

func TestNormalizeDisplayName(t *testing.T) {
	got, err := NormalizeDisplayName("name", "  Field Operations  ")
	require.NoError(t, err)
	assert.Equal(t, "Field Operations", got, "surrounding whitespace is trimmed")

	got, err = NormalizeDisplayName("name", strings.Repeat("é", MaxDisplayNameLen))
	require.NoError(t, err, "the limit counts characters, not bytes")
	assert.Len(t, []rune(got), MaxDisplayNameLen)

	for _, bad := range []string{"", "   ", "Ops\x00", "Ops\nTeam", "\xff\xfe", strings.Repeat("a", MaxDisplayNameLen+1)} {
		_, err := NormalizeDisplayName("display_name", bad)
		require.Error(t, err, "%q", bad)
		var de *DomainError
		require.True(t, errors.As(err, &de))
		assert.Equal(t, "display_name", de.Details["field"])
	}
}
