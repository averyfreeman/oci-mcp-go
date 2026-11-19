package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
)

const maxBucketEmptyCheckPages = 20

type createBucketArgs struct {
	scopedArgs
	Name string `json:"name"`
}

type bucketTagArgs struct {
	scopedArgs
	Bucket string            `json:"bucket"`
	Tags   map[string]string `json:"tags"`
}

type bucketDeleteArgs struct {
	scopedArgs
	Bucket string `json:"bucket"`
}

func registerBucketWrites(r *Registry, client *objectstorage.ObjectStorageClient) {
	addWrite(r, "objectstorage.ObjectStorageClient.CreateBucket", "storage", "Create a private bucket with a stable name", func(ctx context.Context, in createBucketArgs) (map[string]any, error) {
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		if err := validateName(in.Name); err != nil {
			return nil, err
		}
		namespace, err := getNamespace(ctx, client)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"namespace":        namespace,
			"compartmentId":    in.CompartmentID,
			"publicAccessType": string(objectstorage.CreateBucketDetailsPublicAccessTypeNopublicaccess),
		}, nil
	}, func(ctx context.Context, in createBucketArgs, before map[string]any, requestID string) (map[string]any, error) {
		namespace := previewString(before, "namespace")
		if namespace == nil {
			return nil, errors.New("approved bucket namespace is missing")
		}
		res, err := client.CreateBucket(ctx, objectstorage.CreateBucketRequest{
			NamespaceName: namespace,
			CreateBucketDetails: objectstorage.CreateBucketDetails{
				Name:             &in.Name,
				CompartmentId:    &in.CompartmentID,
				PublicAccessType: objectstorage.CreateBucketDetailsPublicAccessTypeNopublicaccess,
			},
			OpcClientRequestId: &requestID,
			RequestMetadata:    requestMetadata(),
		})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(&in.Name, res.OpcRequestId, nil, "created"), nil
	})

	addWrite(r, "objectstorage.ObjectStorageClient.UpdateBucket", "storage", "Merge approved free-form tags on a private bucket", func(ctx context.Context, in bucketTagArgs) (map[string]any, error) {
		if err := validateTags(in.Tags); err != nil {
			return nil, err
		}
		_, bucket, etag, err := r.privateBucket(ctx, client, in.CompartmentID, in.Bucket)
		if err != nil {
			return nil, err
		}
		touchedBefore := make(map[string]string)
		for key := range in.Tags {
			if value, ok := bucket.FreeformTags[key]; ok {
				touchedBefore[key] = value
			}
		}
		return map[string]any{"etag": etag, "touchedTagsBefore": touchedBefore}, nil
	}, func(ctx context.Context, in bucketTagArgs, before map[string]any, requestID string) (map[string]any, error) {
		namespace, bucket, _, err := r.privateBucket(ctx, client, in.CompartmentID, in.Bucket)
		if err != nil {
			return nil, err
		}
		etag := previewString(before, "etag")
		if etag == nil || value(bucket.ETag) != *etag {
			return nil, errors.New("bucket changed during apply")
		}
		res, err := client.UpdateBucket(ctx, objectstorage.UpdateBucketRequest{
			NamespaceName: namespace,
			BucketName:    &in.Bucket,
			IfMatch:       etag,
			UpdateBucketDetails: objectstorage.UpdateBucketDetails{
				FreeformTags: mergeTags(bucket.FreeformTags, in.Tags),
			},
			OpcClientRequestId: &requestID,
			RequestMetadata:    requestMetadata(),
		})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(&in.Bucket, res.OpcRequestId, nil, "updated"), nil
	})

	addWrite(r, "objectstorage.ObjectStorageClient.DeleteBucket", "storage", "Delete an exact private bucket after verifying it is empty", func(ctx context.Context, in bucketDeleteArgs) (map[string]any, error) {
		namespace, _, etag, err := r.privateBucket(ctx, client, in.CompartmentID, in.Bucket)
		if err != nil {
			return nil, err
		}
		if err := verifyEmptyBucket(ctx, client, value(namespace), in.Bucket); err != nil {
			return nil, err
		}
		return map[string]any{"namespace": value(namespace), "etag": etag, "empty": true}, nil
	}, func(ctx context.Context, in bucketDeleteArgs, before map[string]any, requestID string) (map[string]any, error) {
		namespace := previewString(before, "namespace")
		etag := previewString(before, "etag")
		if namespace == nil || etag == nil {
			return nil, errors.New("approved bucket namespace or ETag is missing")
		}
		res, err := client.DeleteBucket(ctx, objectstorage.DeleteBucketRequest{
			NamespaceName:      namespace,
			BucketName:         &in.Bucket,
			IfMatch:            etag,
			OpcClientRequestId: &requestID,
			RequestMetadata:    requestMetadata(),
		})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(&in.Bucket, res.OpcRequestId, nil, "deleteAccepted"), nil
	})
}

func (r *Registry) privateBucket(ctx context.Context, client *objectstorage.ObjectStorageClient, compartment, name string) (*string, objectstorage.GetBucketResponse, string, error) {
	if err := r.CheckCompartment(compartment); err != nil {
		return nil, objectstorage.GetBucketResponse{}, "", err
	}
	if err := validateName(name); err != nil {
		return nil, objectstorage.GetBucketResponse{}, "", err
	}
	namespace, bucket, err := r.scopedBucket(ctx, client, compartment, name)
	if err != nil {
		return nil, bucket, "", err
	}
	if value(bucket.Name) != name {
		return nil, bucket, "", errors.New("OCI returned a different bucket name")
	}
	if bucket.PublicAccessType != objectstorage.BucketPublicAccessTypeNopublicaccess {
		return nil, bucket, "", errors.New("bucket must have NoPublicAccess")
	}
	etag, err := requireETag(bucket.ETag)
	if err != nil {
		return nil, bucket, "", err
	}
	return &namespace, bucket, etag, nil
}

func verifyEmptyBucket(ctx context.Context, client *objectstorage.ObjectStorageClient, namespace, bucket string) error {
	if err := verifyNoObjects(ctx, client, namespace, bucket); err != nil {
		return err
	}
	if err := verifyNoObjectVersions(ctx, client, namespace, bucket); err != nil {
		return err
	}
	return verifyNoMultipartUploads(ctx, client, namespace, bucket)
}

func verifyNoObjects(ctx context.Context, client *objectstorage.ObjectStorageClient, namespace, bucket string) error {
	seen := map[string]bool{}
	start := ""
	for page := 0; page < maxBucketEmptyCheckPages; page++ {
		res, err := client.ListObjects(ctx, objectstorage.ListObjectsRequest{
			NamespaceName:   &namespace,
			BucketName:      &bucket,
			Start:           optional(start),
			Limit:           common.Int(1000),
			RequestMetadata: requestMetadata(),
		})
		if err != nil {
			return fmt.Errorf("list bucket objects: %w", serviceError(err))
		}
		if len(res.Objects) != 0 || len(res.Prefixes) != 0 {
			return errors.New("bucket contains objects")
		}
		next := value(res.NextStartWith)
		if next == "" {
			return nil
		}
		if next == start || seen[next] {
			return errors.New("object listing returned a repeated continuation")
		}
		seen[next] = true
		start = next
	}
	return fmt.Errorf("object listing exceeded %d pages", maxBucketEmptyCheckPages)
}

func verifyNoObjectVersions(ctx context.Context, client *objectstorage.ObjectStorageClient, namespace, bucket string) error {
	seen := map[string]bool{}
	pageToken := ""
	for page := 0; page < maxBucketEmptyCheckPages; page++ {
		res, err := client.ListObjectVersions(ctx, objectstorage.ListObjectVersionsRequest{
			NamespaceName:   &namespace,
			BucketName:      &bucket,
			Limit:           common.Int(1000),
			Page:            optional(pageToken),
			RequestMetadata: requestMetadata(),
		})
		if err != nil {
			return fmt.Errorf("list bucket object versions: %w", serviceError(err))
		}
		if len(res.Items) != 0 || len(res.Prefixes) != 0 {
			return errors.New("bucket contains object versions")
		}
		next := value(res.OpcNextPage)
		if next == "" {
			return nil
		}
		if next == pageToken || seen[next] {
			return errors.New("object-version listing returned a repeated continuation")
		}
		seen[next] = true
		pageToken = next
	}
	return fmt.Errorf("object-version listing exceeded %d pages", maxBucketEmptyCheckPages)
}

func verifyNoMultipartUploads(ctx context.Context, client *objectstorage.ObjectStorageClient, namespace, bucket string) error {
	seen := map[string]bool{}
	pageToken := ""
	for page := 0; page < maxBucketEmptyCheckPages; page++ {
		res, err := client.ListMultipartUploads(ctx, objectstorage.ListMultipartUploadsRequest{
			NamespaceName:   &namespace,
			BucketName:      &bucket,
			Limit:           common.Int(1000),
			Page:            optional(pageToken),
			RequestMetadata: requestMetadata(),
		})
		if err != nil {
			return fmt.Errorf("list bucket multipart uploads: %w", serviceError(err))
		}
		if len(res.Items) != 0 {
			return errors.New("bucket contains incomplete multipart uploads")
		}
		next := value(res.OpcNextPage)
		if next == "" {
			return nil
		}
		if next == pageToken || seen[next] {
			return errors.New("multipart-upload listing returned a repeated continuation")
		}
		seen[next] = true
		pageToken = next
	}
	return fmt.Errorf("multipart-upload listing exceeded %d pages", maxBucketEmptyCheckPages)
}
