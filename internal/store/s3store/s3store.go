package s3store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

type Options struct {
	Endpoint        string
	Region          string
	AccessKey       string
	SecretKey       string
	HTTP            *http.Client
	Clock           clock.Clock
	Metrics         *obs.Metrics
	ConnectTimeout  time.Duration
	ResponseTimeout time.Duration
	MaxAttempts     int
}

type Store struct {
	client   *s3.Client
	uploader *transfermanager.Client
	clock    clock.Clock
	metrics  *obs.Metrics
}

func New(o Options) *Store {
	cfg := aws.Config{
		Region:                     o.Region,
		Credentials:                credentials.NewStaticCredentialsProvider(o.AccessKey, o.SecretKey, ""),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	if o.HTTP != nil {
		cfg.HTTPClient = o.HTTP
	} else {
		cfg.HTTPClient = awshttp.NewBuildableClient().WithDialerOptions(func(d *net.Dialer) {
			d.Timeout = durationOr(o.ConnectTimeout, 5*time.Second)
		}).WithTransportOptions(func(t *http.Transport) {
			t.MaxIdleConnsPerHost = 64
			t.TLSHandshakeTimeout = durationOr(o.ConnectTimeout, 5*time.Second)
			t.ResponseHeaderTimeout = durationOr(o.ResponseTimeout, 20*time.Second)
		})
	}
	if o.MaxAttempts > 0 {
		attempts := o.MaxAttempts
		cfg.Retryer = func() aws.Retryer { return retry.AddWithMaxAttempts(retry.NewStandard(), attempts) }
	}
	client := s3.NewFromConfig(cfg, func(so *s3.Options) {
		so.BaseEndpoint = aws.String(o.Endpoint)
		so.UsePathStyle = true
	})
	c := o.Clock
	if c == nil {
		c = clock.Real{}
	}
	return &Store{
		clock:   c,
		metrics: o.Metrics,
		client:  client,
		uploader: transfermanager.New(client, func(to *transfermanager.Options) {
			to.PartSizeBytes = 16 << 20
			to.Concurrency = 4
		}),
	}
}

func durationOr(d, fallback time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return fallback
}

func result(err error) string {
	switch {
	case err == nil:
		return obs.ResultOK
	case apperr.Is(err, apperr.NotFound):
		return obs.ResultNotFound
	case errors.Is(err, context.Canceled) || strings.HasSuffix(apperr.MessageOf(err), ": canceled"):
		return obs.ResultCanceled
	}
	return obs.ResultError
}

func (s *Store) observe(operation, bucket string, start time.Time, err *error) {
	s.metrics.ObserveS3(operation, bucket, result(*err), s.clock.Now().Sub(start))
}

func (s *Store) Put(ctx context.Context, bucket, key string, body io.Reader, contentType string) (err error) {
	defer s.observe("put", bucket, s.clock.Now(), &err)
	in := &transfermanager.UploadObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Body: body}
	if contentType != "" {
		in.ContentType = aws.String(contentType)
	}
	if _, err := s.uploader.UploadObject(ctx, in); err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) {
			return ae
		}
		return mapErr(err, "put object")
	}
	return nil
}

func (s *Store) Get(ctx context.Context, bucket, key string, rng *model.ByteRange) (_ io.ReadCloser, _ model.ObjectInfo, err error) {
	defer s.observe("get", bucket, s.clock.Now(), &err)
	in := &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)}
	if rng != nil {
		spec := fmt.Sprintf("bytes=%d-", rng.Start)
		if rng.End >= 0 {
			spec += fmt.Sprint(rng.End)
		}
		in.Range = aws.String(spec)
	}
	out, err := s.client.GetObject(ctx, in)
	if err != nil {
		return nil, model.ObjectInfo{}, mapErr(err, "get object")
	}
	info := model.ObjectInfo{
		Size:        aws.ToInt64(out.ContentLength),
		ETag:        aws.ToString(out.ETag),
		ContentType: aws.ToString(out.ContentType),
	}
	if out.LastModified != nil {
		info.LastModified = out.LastModified.UTC()
	}
	return out.Body, info, nil
}

func (s *Store) Head(ctx context.Context, bucket, key string) (_ model.ObjectInfo, err error) {
	defer s.observe("head", bucket, s.clock.Now(), &err)
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		return model.ObjectInfo{}, mapErr(err, "head object")
	}
	info := model.ObjectInfo{Size: aws.ToInt64(out.ContentLength), ETag: aws.ToString(out.ETag), ContentType: aws.ToString(out.ContentType)}
	if out.LastModified != nil {
		info.LastModified = out.LastModified.UTC()
	}
	return info, nil
}

func (s *Store) List(ctx context.Context, bucket, prefix, startAfter string, limit int) (_ model.ObjectPage, err error) {
	defer s.observe("list", bucket, s.clock.Now(), &err)
	in := &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(prefix)}
	if startAfter != "" {
		in.StartAfter = aws.String(startAfter)
	}
	if limit > 0 {
		in.MaxKeys = aws.Int32(int32(min(limit, 1000)))
	}
	out, err := s.client.ListObjectsV2(ctx, in)
	if err != nil {
		return model.ObjectPage{}, mapErr(err, "list objects")
	}
	page := model.ObjectPage{Objects: make([]model.ListedObject, 0, len(out.Contents)), Truncated: aws.ToBool(out.IsTruncated)}
	for _, o := range out.Contents {
		obj := model.ListedObject{Key: aws.ToString(o.Key), Size: aws.ToInt64(o.Size)}
		if o.LastModified != nil {
			obj.LastModified = o.LastModified.UTC()
		}
		page.Objects = append(page.Objects, obj)
	}
	return page, nil
}

func (s *Store) Delete(ctx context.Context, bucket, key string) error {
	start := s.clock.Now()
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		err = mapErr(err, "delete object")
	}
	s.observe("delete", bucket, start, &err)
	if apperr.Is(err, apperr.NotFound) {
		return nil
	}
	return err
}

func (s *Store) Copy(ctx context.Context, bucket, from, to string) (err error) {
	defer s.observe("copy", bucket, s.clock.Now(), &err)
	source := bucket + "/" + (&url.URL{Path: from}).EscapedPath()
	_, err = s.client.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(bucket), Key: aws.String(to), CopySource: aws.String(source)})
	if err != nil {
		return mapErr(err, "copy object")
	}
	return nil
}

func (s *Store) CheckBucket(ctx context.Context, bucket string) (err error) {
	defer s.observe("head_bucket", bucket, s.clock.Now(), &err)
	_, err = s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
	if err != nil {
		return mapErr(err, "bucket "+bucket)
	}
	return nil
}

func (s *Store) CreateBucket(ctx context.Context, bucket string) (err error) {
	defer s.observe("create_bucket", bucket, s.clock.Now(), &err)
	_, err = s.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	if err != nil {
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) && (apiErr.ErrorCode() == "BucketAlreadyOwnedByYou" || apiErr.ErrorCode() == "BucketAlreadyExists") {
			return nil
		}
		return mapErr(err, "create bucket "+bucket)
	}
	return nil
}

func mapErr(err error, what string) error {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound", "NoSuchBucket":
			return apperr.Wrap(apperr.NotFound, what+": not found", err)
		case "InvalidRange":
			return apperr.Wrap(apperr.Invalid, what+": invalid range", err)
		}
	}
	var respErr *awshttp.ResponseError
	if errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound {
		return apperr.Wrap(apperr.NotFound, what+": not found", err)
	}
	if errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "context canceled") {
		return apperr.Wrap(apperr.Unavailable, what+": canceled", err)
	}
	return apperr.Wrap(apperr.Unavailable, what+" failed", err)
}
