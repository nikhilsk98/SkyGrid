// Package migrations embeds the SQL schema files so tools running far from
// the repository (for example cmd/ops on AWS) can apply them over the network.
package migrations

import "embed"

// Metadata holds the metadata-DB schema files, applied in name order.
//
//go:embed metadata/*.sql
var Metadata embed.FS

// Shard holds the shard schema files, applied in name order.
//
//go:embed shard/*.sql
var Shard embed.FS
