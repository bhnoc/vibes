package capture

import (
	"bytes"
	"context"
	"fmt"
	"log"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// awsS3Uploader is the production S3Uploader backed by aws-sdk-go-v2.
//
// Credentials are resolved exclusively by the SDK's default credential chain, which on
// EC2 means the IAM instance role. Nothing here reads, stores, or logs credentials, and
// bucket names always arrive from configuration (flags/env), never from source.
type awsS3Uploader struct {
	client *s3.Client
}

// NewAWSS3Uploader builds an S3 uploader using the default AWS credential chain.
// region may be empty, in which case the SDK resolves it from the environment
// (AWS_REGION) or EC2 IMDS.
func NewAWSS3Uploader(ctx context.Context, region string) (S3Uploader, error) {
	opts := []func(*awsconfig.LoadOptions) error{}
	if region != "" {
		opts = append(opts, awsconfig.WithRegion(region))
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}
	if cfg.Region == "" {
		return nil, fmt.Errorf("no AWS region resolved (set -s3-region or AWS_REGION)")
	}
	log.Printf("📦 S3 uploader ready (region %s, default credential chain)", cfg.Region)
	return &awsS3Uploader{client: s3.NewFromConfig(cfg)}, nil
}

func (u *awsS3Uploader) PutObject(ctx context.Context, bucket, key string, body []byte, contentType, contentEncoding string) error {
	_, err := u.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:          &bucket,
		Key:             &key,
		Body:            bytes.NewReader(body),
		ContentType:     &contentType,
		ContentEncoding: &contentEncoding,
	})
	return err
}
