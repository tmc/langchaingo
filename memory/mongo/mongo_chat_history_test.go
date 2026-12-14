package mongo

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewMongoDBChatMessageHistoryOptions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	_, err := NewMongoDBChatMessageHistory(ctx, WithSessionID("test"))
	assert.Equal(t, errMongoInvalidURL, err)

	_, err = NewMongoDBChatMessageHistory(ctx, WithConnectionURL("mongodb://localhost:27017"))
	assert.Equal(t, errMongoInvalidSessionID, err)
}
