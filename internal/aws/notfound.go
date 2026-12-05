package aws

import (
	"errors"

	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// IsNoSuchKey reports whether err from S3Client.GetObject means the object does
// not exist, as opposed to a failed request (access denied, missing bucket,
// network error).
func IsNoSuchKey(err error) bool {
	var noSuchKey *s3types.NoSuchKey
	if errors.As(err, &noSuchKey) {
		return true
	}
	var notFound *s3types.NotFound
	return errors.As(err, &notFound)
}
