package s3

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/google/uuid"
)

// ClientConfig holds the S3 client configuration
type ClientConfig struct {
	Endpoint         string
	Region           string
	AccessKeyID      string
	SecretAccessKey  string
	MediaBucket      string // Bucket for processed media (HLS, thumbnails, sounds)
	VideoInputBucket string // Bucket for source video uploads (triggers processing pipeline)
	UsePathStyle     bool   // For MinIO compatibility
	UploadExpiry     time.Duration
	MultipartSize    int64 // Threshold for multipart uploads (100MB default)
}

// Client wraps the S3 SDK client with video-specific operations
type Client struct {
	s3Client      *s3.Client
	presignClient *s3.PresignClient
	mediaBucket   string
	inputBucket   string
	uploadExpiry  time.Duration
	multipartSize int64
}

// PresignedUploadResult contains the result of generating a presigned upload URL
type PresignedUploadResult struct {
	UploadURL        string
	Headers          map[string]string
	ExpiresAt        time.Time
	S3Key            string
	S3Bucket         string
	IsMultipart      bool
	UploadID         string
	Parts            []UploadPart
	OriginalFilename string // Store user's original filename for DB
}

// UploadPart represents a part in a multipart upload
type UploadPart struct {
	PartNumber int32
	UploadURL  string
	StartByte  int64
	EndByte    int64
}

// CompletedPart represents a completed part in a multipart upload
type CompletedPart struct {
	PartNumber int32
	ETag       string
}

// NewClient creates a new S3 client
func NewClient(cfg ClientConfig) (*Client, error) {
	// Create AWS config
	awsCfg, err := config.LoadDefaultConfig(context.Background(),
		config.WithRegion(cfg.Region),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			cfg.AccessKeyID,
			cfg.SecretAccessKey,
			"",
		)),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}

	// Create S3 client with custom endpoint for MinIO
	s3Options := func(o *s3.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
		}
		o.UsePathStyle = cfg.UsePathStyle
	}

	s3Client := s3.NewFromConfig(awsCfg, s3Options)
	presignClient := s3.NewPresignClient(s3Client)

	// Set defaults
	uploadExpiry := cfg.UploadExpiry
	if uploadExpiry == 0 {
		uploadExpiry = 15 * time.Minute
	}

	multipartSize := cfg.MultipartSize
	if multipartSize == 0 {
		multipartSize = 100 * 1024 * 1024 // 100MB
	}

	return &Client{
		s3Client:      s3Client,
		presignClient: presignClient,
		mediaBucket:   cfg.MediaBucket,
		inputBucket:   cfg.VideoInputBucket,
		uploadExpiry:  uploadExpiry,
		multipartSize: multipartSize,
	}, nil
}

// GenerateVideoUploadURL generates a presigned URL for uploading a video
// Path format: videos/{userID}/{videoID}/source.{ext}
// Uploads go to the input bucket so the processing pipeline can pick them up.
func (c *Client) GenerateVideoUploadURL(ctx context.Context, userID, videoID uuid.UUID, filename, contentType string, fileSize int64) (*PresignedUploadResult, error) {
	ext := filepath.Ext(filename)
	if ext == "" {
		ext = ".mp4" // Default extension
	}
	s3Key := fmt.Sprintf("videos/%s/%s/source%s", userID.String(), videoID.String(), ext)

	var result *PresignedUploadResult
	var err error

	// Check if we need multipart upload
	if fileSize > c.multipartSize {
		result, err = c.generateMultipartUpload(ctx, c.inputBucket, s3Key, contentType, fileSize)
	} else {
		result, err = c.generateSingleUpload(ctx, c.inputBucket, s3Key, contentType)
	}

	if err != nil {
		return nil, err
	}

	// Store original filename for database
	result.OriginalFilename = filename
	return result, nil
}

// GenerateThumbnailUploadURL generates a presigned URL for uploading a thumbnail.
// Path format: videos/{userID}/{videoID}/thumbnail/default.{ext}
func (c *Client) GenerateThumbnailUploadURL(ctx context.Context, userID, videoID uuid.UUID, filename, contentType string) (*PresignedUploadResult, error) {
	ext := filepath.Ext(filename)
	if ext == "" {
		ext = ".jpg" // Default extension
	}
	s3Key := fmt.Sprintf("videos/%s/%s/thumbnail/default%s", userID.String(), videoID.String(), ext)
	result, err := c.generateSingleUpload(ctx, c.mediaBucket, s3Key, contentType)
	if err != nil {
		return nil, err
	}
	result.OriginalFilename = filename
	return result, nil
}

// GenerateSoundUploadURL generates a presigned URL for uploading a sound
// Path format: sounds/{soundID}/audio.{ext}
func (c *Client) GenerateSoundUploadURL(ctx context.Context, soundID uuid.UUID, filename, contentType string) (*PresignedUploadResult, error) {
	ext := filepath.Ext(filename)
	if ext == "" {
		ext = ".mp3" // Default extension
	}
	s3Key := fmt.Sprintf("sounds/%s/audio%s", soundID.String(), ext)
	result, err := c.generateSingleUpload(ctx, c.mediaBucket, s3Key, contentType)
	if err != nil {
		return nil, err
	}
	result.OriginalFilename = filename
	return result, nil
}

// generateSingleUpload generates a presigned URL for a single PUT upload
func (c *Client) generateSingleUpload(ctx context.Context, bucket, key, contentType string) (*PresignedUploadResult, error) {
	expiresAt := time.Now().Add(c.uploadExpiry)

	presignReq, err := c.presignClient.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(bucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
	}, s3.WithPresignExpires(c.uploadExpiry))
	if err != nil {
		return nil, fmt.Errorf("failed to generate presigned URL: %w", err)
	}

	headers := make(map[string]string)
	headers["Content-Type"] = contentType
	for key, vals := range presignReq.SignedHeader {
		if len(vals) > 0 {
			headers[key] = vals[0]
		}
	}

	return &PresignedUploadResult{
		UploadURL:   presignReq.URL,
		Headers:     headers,
		ExpiresAt:   expiresAt,
		S3Key:       key,
		S3Bucket:    bucket,
		IsMultipart: false,
	}, nil
}

// generateMultipartUpload generates presigned URLs for multipart upload
func (c *Client) generateMultipartUpload(ctx context.Context, bucket, key, contentType string, fileSize int64) (*PresignedUploadResult, error) {
	expiresAt := time.Now().Add(c.uploadExpiry)

	// Initiate multipart upload
	createResp, err := c.s3Client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket:      aws.String(bucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create multipart upload: %w", err)
	}

	uploadID := *createResp.UploadId

	// Calculate parts
	partSize := c.multipartSize
	numParts := (fileSize + partSize - 1) / partSize

	parts := make([]UploadPart, 0, numParts)
	for i := int64(0); i < numParts; i++ {
		partNumber := int32(i + 1)
		startByte := i * partSize
		endByte := startByte + partSize - 1
		if endByte >= fileSize {
			endByte = fileSize - 1
		}

		// Generate presigned URL for this part
		presignReq, err := c.presignClient.PresignUploadPart(ctx, &s3.UploadPartInput{
			Bucket:     aws.String(bucket),
			Key:        aws.String(key),
			UploadId:   aws.String(uploadID),
			PartNumber: aws.Int32(partNumber),
		}, s3.WithPresignExpires(c.uploadExpiry))
		if err != nil {
			// Abort the multipart upload on error
			c.AbortMultipartUpload(ctx, bucket, key, uploadID)
			return nil, fmt.Errorf("failed to generate presigned URL for part %d: %w", partNumber, err)
		}

		parts = append(parts, UploadPart{
			PartNumber: partNumber,
			UploadURL:  presignReq.URL,
			StartByte:  startByte,
			EndByte:    endByte,
		})
	}

	return &PresignedUploadResult{
		UploadURL:   "", // No single URL for multipart
		Headers:     map[string]string{"Content-Type": contentType},
		ExpiresAt:   expiresAt,
		S3Key:       key,
		S3Bucket:    bucket,
		IsMultipart: true,
		UploadID:    uploadID,
		Parts:       parts,
	}, nil
}

// CompleteMultipartUpload completes a multipart upload
func (c *Client) CompleteMultipartUpload(ctx context.Context, bucket, key, uploadID string, parts []CompletedPart) error {
	completedParts := make([]types.CompletedPart, len(parts))
	for i, p := range parts {
		completedParts[i] = types.CompletedPart{
			PartNumber: aws.Int32(p.PartNumber),
			ETag:       aws.String(p.ETag),
		}
	}

	_, err := c.s3Client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:   aws.String(bucket),
		Key:      aws.String(key),
		UploadId: aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{
			Parts: completedParts,
		},
	})
	if err != nil {
		return fmt.Errorf("failed to complete multipart upload: %w", err)
	}

	return nil
}

// AbortMultipartUpload aborts a multipart upload
func (c *Client) AbortMultipartUpload(ctx context.Context, bucket, key, uploadID string) error {
	_, err := c.s3Client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{
		Bucket:   aws.String(bucket),
		Key:      aws.String(key),
		UploadId: aws.String(uploadID),
	})
	return err
}

// HeadObject checks if an object exists and returns its metadata
func (c *Client) HeadObject(ctx context.Context, bucket, key string) (*s3.HeadObjectOutput, error) {
	return c.s3Client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
}

// UploadObject uploads data directly to S3
func (c *Client) UploadObject(ctx context.Context, bucket, key, contentType string, body io.Reader, size int64) (string, error) {
	output, err := c.s3Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(bucket),
		Key:           aws.String(key),
		Body:          body,
		ContentType:   aws.String(contentType),
		ContentLength: aws.Int64(size),
	})
	if err != nil {
		return "", fmt.Errorf("failed to upload object: %w", err)
	}

	etag := ""
	if output.ETag != nil {
		etag = *output.ETag
	}
	return etag, nil
}

// DeleteObject deletes an object from S3
func (c *Client) DeleteObject(ctx context.Context, bucket, key string) error {
	_, err := c.s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	return err
}

// DeleteObjects deletes multiple objects from S3
func (c *Client) DeleteObjects(ctx context.Context, bucket string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}

	objects := make([]types.ObjectIdentifier, len(keys))
	for i, key := range keys {
		objects[i] = types.ObjectIdentifier{
			Key: aws.String(key),
		}
	}

	_, err := c.s3Client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
		Bucket: aws.String(bucket),
		Delete: &types.Delete{
			Objects: objects,
		},
	})
	return err
}

// ListObjectKeys returns object keys under a prefix (single page).
// Intended for narrow prefixes like a single video's folder.
func (c *Client) ListObjectKeys(ctx context.Context, bucket, prefix string, maxKeys int32) ([]string, error) {
	if maxKeys <= 0 {
		maxKeys = 1000
	}

	out, err := c.s3Client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
		Bucket:  aws.String(bucket),
		Prefix:  aws.String(prefix),
		MaxKeys: aws.Int32(maxKeys),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list objects: %w", err)
	}

	keys := make([]string, 0, len(out.Contents))
	for _, obj := range out.Contents {
		if obj.Key != nil && *obj.Key != "" {
			keys = append(keys, *obj.Key)
		}
	}
	sort.Strings(keys)
	return keys, nil
}

// GenerateDownloadURL generates a presigned URL for downloading an object
func (c *Client) GenerateDownloadURL(ctx context.Context, bucket, key string, expiry time.Duration) (string, error) {
	presignReq, err := c.presignClient.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(expiry))
	if err != nil {
		return "", fmt.Errorf("failed to generate download URL: %w", err)
	}
	return presignReq.URL, nil
}

// GetMediaBucket returns the media bucket name
func (c *Client) GetMediaBucket() string {
	return c.mediaBucket
}

// GetInputBucket returns the video input bucket name
func (c *Client) GetInputBucket() string {
	return c.inputBucket
}

// CopyObject copies an object within S3
func (c *Client) CopyObject(ctx context.Context, sourceBucket, sourceKey, destBucket, destKey string) error {
	_, err := c.s3Client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:     aws.String(destBucket),
		Key:        aws.String(destKey),
		CopySource: aws.String(fmt.Sprintf("%s/%s", sourceBucket, sourceKey)),
	})
	return err
}
