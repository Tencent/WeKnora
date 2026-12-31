package file

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStorageBucketBoundaries(t *testing.T) {
	oss := &ossFileService{bucketName: "main", tempBucketName: "temp"}
	tos := &tosFileService{bucketName: "main", tempBucketName: "temp"}
	for scheme, parse := range map[string]func(string) (string, string, error){
		"oss": oss.parseFilePath,
		"tos": tos.parseFilePath,
	} {
		t.Run(scheme, func(t *testing.T) {
			for _, prefix := range []string{"", "storage://backend/"} {
				for _, bucket := range []string{"main", "temp"} {
					actual, key, err := parse(prefix + scheme + "://" + bucket + "/tenant/file")
					require.NoError(t, err)
					require.Equal(t, bucket, actual)
					require.Equal(t, "tenant/file", key)
				}
				_, _, err := parse(prefix + scheme + "://other/tenant/file")
				require.Error(t, err)
			}
		})
	}
}
