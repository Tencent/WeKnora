package feishusafety

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type consumerRedisReply string

func (e consumerRedisReply) Error() string { return string(e) }
func (e consumerRedisReply) RedisError()   {}

func TestAutomaticConsumerReadConflictRequiresExactRedisReply(t *testing.T) {
	require.True(t, automaticConsumerReadConflict(consumerRedisReply("SYSTEM_CONSUMER_READ_CONFLICT")))
	require.True(t, automaticConsumerReadConflict(consumerRedisReply("ERR SYSTEM_CONSUMER_READ_CONFLICT")))
	for _, err := range []error{
		errors.New("SYSTEM_CONSUMER_READ_CONFLICT"),
		consumerRedisReply("SYSTEM_CONSUMER_UNCONFIRMED"),
		consumerRedisReply("SYSTEM_CONSUMER_READ_CONFLICT extra"),
		ErrControlTemporarilyUnavailable,
	} {
		require.False(t, automaticConsumerReadConflict(err))
	}
}
