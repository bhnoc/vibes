package capture

import (
	"context"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type awsS3ZeekClient struct {
	client *s3.Client
}

func newAWSS3ZeekClient(ctx context.Context, region string) (s3ZeekClient, error) {
	options := []func(*awsconfig.LoadOptions) error{}
	if region != "" {
		options = append(options, awsconfig.WithRegion(region))
	}
	config, err := awsconfig.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}
	if config.Region == "" {
		return nil, fmt.Errorf("no AWS region resolved")
	}
	return &awsS3ZeekClient{client: s3.NewFromConfig(config)}, nil
}

func (client *awsS3ZeekClient) ListObjectsV2(ctx context.Context, bucket, prefix, token string) (s3ZeekPage, error) {
	input := &s3.ListObjectsV2Input{Bucket: &bucket, Prefix: &prefix}
	if token != "" {
		input.ContinuationToken = &token
	}
	output, err := client.client.ListObjectsV2(ctx, input)
	if err != nil {
		return s3ZeekPage{}, fmt.Errorf("list objects: %w", err)
	}
	page := s3ZeekPage{Keys: make([]string, 0, len(output.Contents)), Sizes: make(map[string]int64, len(output.Contents))}
	for _, object := range output.Contents {
		key := aws.ToString(object.Key)
		page.Keys = append(page.Keys, key)
		page.Sizes[key] = aws.ToInt64(object.Size)
	}
	if aws.ToBool(output.IsTruncated) {
		page.NextToken = aws.ToString(output.NextContinuationToken)
	}
	return page, nil
}

func (client *awsS3ZeekClient) GetObject(ctx context.Context, bucket, key string) (io.ReadCloser, error) {
	output, err := client.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &bucket, Key: &key})
	if err != nil {
		return nil, fmt.Errorf("get object: %w", err)
	}
	return output.Body, nil
}
