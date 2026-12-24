package audit

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRetentionTableDescriptors(t *testing.T) {
	assert.Equal(t, "audit_event", RetentionTable(nil).Parent)
	assert.Equal(t, 0, RetentionTable(nil).RetentionMonths)

	custom := RetentionTableWithMonths(nil, 24)
	assert.Equal(t, "audit_event", custom.Parent)
	assert.Equal(t, 24, custom.RetentionMonths)
}
