package domain

// Field name constants for indexed chunks.
const (
	FieldChunkID     = "chunk_id"
	FieldSourceID    = "source_id"
	FieldSourceURI   = "source_uri"
	FieldChunkURI    = "chunk_uri"
	FieldSourceTitle = "source_title"
	FieldSourcePath  = "source_path"
	FieldPathLabels  = "path_labels"
	FieldHeadingPath = "heading_path"
	FieldContent     = "content"
	FieldKeywords    = "keywords"
	FieldStartLine   = "start_line"
	FieldEndLine     = "end_line"
)

// Exact field name constants: each indexes a searchable field's text again,
// unstemmed and with stop words kept, for exact-phrase matching. The exact
// path field indexes the source path instead of the de-duplicated path labels.
const (
	FieldContentExact     = "content_exact"
	FieldSourceTitleExact = "source_title_exact"
	FieldHeadingPathExact = "heading_path_exact"
	FieldKeywordsExact    = "keywords_exact"
	FieldPathLabelsExact  = "path_labels_exact"
)
