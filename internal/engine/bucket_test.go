package engine

import (
	"testing"

	"example.com/packhouse/internal/model"
)

func TestBucketName(t *testing.T) {
	t.Parallel()
	if BucketName("p-", model.FormatMaven, TypeHosted) != "p-maven-hosted" || BucketName("p-", model.FormatGo, TypeProxy) != "p-cache" || BucketName("p-", model.FormatMaven, TypeGroup) != "" {
		t.Fatal("BucketName")
	}
}
