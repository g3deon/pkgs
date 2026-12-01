// Package s3 is an objectstore.Store that keeps objects in an S3-compatible bucket: AWS S3,
// Cloudflare R2 or MinIO, any server that speaks the S3 protocol. The driver is being built in steps:
// this file describes the settings, which are complete, and the secret.
//
// # Settings
//
// Config is the store's section of a program's configuration and carries the tags config reads. Each
// setting has an environment variable and a key in the stage file's YAML:
//
//	Endpoint         OBJECTSTORE_S3_ENDPOINT           endpoint         (empty: AWS S3 for the region)
//	Region           OBJECTSTORE_S3_REGION             region           (default us-east-1)
//	Bucket           OBJECTSTORE_S3_BUCKET             bucket           (required)
//	AccessKeyID      OBJECTSTORE_S3_ACCESS_KEY_ID      accessKeyID      (required)
//	SecretAccessKey  OBJECTSTORE_S3_SECRET_ACCESS_KEY  secretAccessKey  (required)
//	PathStyle        OBJECTSTORE_S3_PATH_STYLE         pathStyle        (default false)
//	PartSizeMiB      OBJECTSTORE_S3_PART_SIZE_MIB      partSizeMiB      (default 8)
//	Concurrency      OBJECTSTORE_S3_CONCURRENCY        concurrency      (default 2)
//
// The tags are fixed, so one program cannot load two Config sections from the environment (to use
// two buckets, load the second from the stage file only, or build its Config by hand).
//
// # The secret
//
// SecretAccessKey is a Secret, a string that prints "[REDACTED]" through every fmt verb, json,
// log/slog's JSON and text handlers, whether it is printed alone or as a field of a struct. Write it
// in the environment, or sealed in the stage file (enc:v1:..., made by `g3 seal` under the purpose
// config.Purpose("storage.secretAccessKey") for a Config under the key storage); config opens it. A
// plain secret in a stage file is forbidden by the repository's rules.
//
// # Validation
//
// A zero Region, PartSizeMiB or Concurrency takes its default; then a setting out of range is
// objectstore.ErrInvalidConfig with the pairs "setting" (the Go field's name) and "reason", never the
// value. The reasons:
//
//	Endpoint         Not a URL, Not http or https, Has credentials, Has a path
//	                 (empty, or a scheme and a host with no user info, no path but "/", no query, no fragment)
//	Region           Not a region                         ([a-z0-9-], 1 to 32 bytes)
//	Bucket           Empty, Not a bucket name             (3 to 63 bytes of [a-z0-9.-], a letter or digit at both ends)
//	AccessKeyID      Empty, Too long, Not printable ASCII (1 to 128 bytes)
//	SecretAccessKey  Empty
//	PartSizeMiB      below the minimum, above the maximum (5 to 5120, S3's part limits)
//	Concurrency      below the minimum, above the maximum (1 to 64)
package s3
