package v2

import (
	"testing"

	"github.com/milvus-io/milvus-sdk-go/v2/client"
	"github.com/milvus-io/milvus/client/v2/milvusclient"
	"github.com/stretchr/testify/require"
)

func TestConfigAdapterToV2Config(t *testing.T) {
	adapter := ConfigAdapter{}

	// Test v2 config pass-through
	v2Config := milvusclient.ClientConfig{Address: "localhost:19530"}
	result, err := adapter.ToV2Config(v2Config)
	require.NoError(t, err)
	require.Equal(t, v2Config, result)

	// Test v1 config conversion
	v1Config := client.Config{Address: "localhost:19530"}
	result, err = adapter.ToV2Config(v1Config)
	require.NoError(t, err)
	require.Equal(t, "localhost:19530", result.Address)

	// Test string address
	result, err = adapter.ToV2Config("localhost:19530")
	require.NoError(t, err)
	require.Equal(t, "localhost:19530", result.Address)

	// Test unsupported type
	_, err = adapter.ToV2Config(123)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported config type")
}
