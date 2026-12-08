package store

import "strings"

const r2AnalyticsGraphQLQuery = `
query ($accountTag: string!, $bucketName: string!, $storageStart: Time!, $opsStart: Time!, $opsEnd: Time!) {
  viewer {
    accounts(filter: { accountTag: $accountTag }) {
      r2StorageAdaptiveGroups(
        limit: 1
        filter: { bucketName: $bucketName, datetime_geq: $storageStart }
        orderBy: [datetime_DESC]
      ) {
        max {
          payloadSize
          metadataSize
        }
      }
      r2OperationsAdaptiveGroups(
        limit: 1000
        filter: { bucketName: $bucketName, datetime_geq: $opsStart, datetime_leq: $opsEnd }
      ) {
        dimensions {
          actionType
        }
        sum {
          requests
        }
      }
    }
  }
}
`

type r2GraphQLResponse struct {
	Data struct {
		Viewer struct {
			Accounts []struct {
				R2StorageAdaptiveGroups []struct {
					Max struct {
						PayloadSize  int64 `json:"payloadSize"`
						MetadataSize int64 `json:"metadataSize"`
					} `json:"max"`
				} `json:"r2StorageAdaptiveGroups"`
				R2OperationsAdaptiveGroups []struct {
					Dimensions struct {
						ActionType string `json:"actionType"`
					} `json:"dimensions"`
					Sum struct {
						Requests int64 `json:"requests"`
					} `json:"sum"`
				} `json:"r2OperationsAdaptiveGroups"`
			} `json:"accounts"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

type r2OpClass int

const (
	r2OpFree r2OpClass = iota
	r2OpClassA
	r2OpClassB
)

// extractR2Totals sums latest payloadSize + metadataSize and groups monthly
// request counts into Class A and Class B while ignoring free operations.
func extractR2Totals(parsed r2GraphQLResponse) (storedBytes, classA, classB int64) {
	accounts := parsed.Data.Viewer.Accounts
	if len(accounts) == 0 {
		return 0, 0, 0
	}

	acct := accounts[0]
	if len(acct.R2StorageAdaptiveGroups) > 0 {
		latest := acct.R2StorageAdaptiveGroups[0].Max
		if latest.PayloadSize > 0 {
			storedBytes += latest.PayloadSize
		}
		if latest.MetadataSize > 0 {
			storedBytes += latest.MetadataSize
		}
	}

	for _, group := range acct.R2OperationsAdaptiveGroups {
		if group.Sum.Requests <= 0 {
			continue
		}

		switch classifyR2Action(group.Dimensions.ActionType) {
		case r2OpClassA:
			classA += group.Sum.Requests
		case r2OpClassB:
			classB += group.Sum.Requests
		}
	}

	return storedBytes, classA, classB
}

// classifyR2Action maps Cloudflare R2 GraphQL actionType names to Class A,
// Class B, or free operations (deletes and multipart aborts are unbilled).
func classifyR2Action(action string) r2OpClass {
	clean := strings.TrimSpace(action)
	switch clean {
	case "DeleteObject", "DeleteObjects", "DeleteBucket", "AbortMultipartUpload",
		"DeleteBucketEncryption", "DeleteBucketCors", "DeleteBucketLifecycleConfiguration":
		return r2OpFree
	case "ListBuckets", "PutBucket", "ListObjects", "ListObjectsV2", "PutObject",
		"CopyObject", "CompleteMultipartUpload", "CreateMultipartUpload",
		"ListMultipartUploads", "UploadPart", "UploadPartCopy", "ListParts",
		"PutBucketEncryption", "PutBucketCors", "PutBucketLifecycleConfiguration",
		"LifecycleStorageTierTransition":
		return r2OpClassA
	case "HeadBucket", "HeadObject", "GetObject", "UsageSummary", "ReportUsageSummary",
		"GetBucketEncryption", "GetBucketLocation", "GetBucketCors",
		"GetBucketLifecycleConfiguration":
		return r2OpClassB
	}

	switch {
	case strings.HasPrefix(clean, "Delete"), strings.HasPrefix(clean, "Abort"):
		return r2OpFree
	case strings.HasPrefix(clean, "Get"), strings.HasPrefix(clean, "Head"):
		return r2OpClassB
	case strings.HasPrefix(clean, "Put"), strings.HasPrefix(clean, "List"),
		strings.HasPrefix(clean, "Create"), strings.HasPrefix(clean, "Complete"),
		strings.HasPrefix(clean, "Copy"), strings.HasPrefix(clean, "Upload"):
		return r2OpClassA
	default:
		return r2OpFree
	}
}
