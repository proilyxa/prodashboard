package store

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsDuplicateColumnErr(t *testing.T) {
	require.True(t, isDuplicateColumnErr(errors.New("duplicate column name: net_rx")))
	require.True(t, isDuplicateColumnErr(errors.New("SQL logic error: duplicate column name: net_tx (1)")))
	require.False(t, isDuplicateColumnErr(errors.New("database is locked")))
	require.False(t, isDuplicateColumnErr(errors.New("disk I/O error")))
	require.False(t, isDuplicateColumnErr(nil))
}
