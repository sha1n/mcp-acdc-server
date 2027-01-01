package resources

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

// DiscoveryResult is the immutable source and chunk catalog input.
type DiscoveryResult struct {
	Documents []domain.Document
	Chunks    []domain.Chunk
	// UnparsedOntologyBlocks counts documents whose frontmatter has an
	// ontology key that was left unparsed because of WithoutOntology.
	UnparsedOntologyBlocks int
}

// discoveryOps keeps filesystem operations explicit for deterministic error
// handling tests. Each Discover call receives its own immutable value.
type discoveryOps struct {
	canonicalPath func(string) (string, error)
	walkDir       func(string, fs.WalkDirFunc) error
	readFile      func(string) ([]byte, error)
	relativePath  func(string, string) (string, error)
}

func defaultDiscoveryOps() discoveryOps {
	return discoveryOps{
		canonicalPath: canonicalPath,
		walkDir:       filepath.WalkDir,
		readFile:      os.ReadFile,
		relativePath:  filepath.Rel,
	}
}

// discoverPolicy controls how the configured-index path treats a repository
// whose shape the operator did not declare. It never affects validation of the
// invocation itself (patterns, content directory, selected file containment or
// type), nor the handling of individual unreadable, unparsable or
// unaddressable documents, which buildCatalog skips under every policy.
type discoverPolicy struct {
	lenient      bool
	skipOntology bool
}

// DiscoverOption configures discovery behavior.
type DiscoverOption func(*discoverPolicy)

// WithLenientIndex tolerates an empty selection instead of failing startup, and
// prunes dependency and build-output directories during traversal. Used when the
// index configuration is defaulted rather than declared by an operator: nothing
// was declared, so nothing about the repository's shape can be assumed wrong.
// It has no effect in legacy .acdc/resources mode (index == nil), which resolves
// before any policy is applied.
func WithLenientIndex() DiscoverOption {
	return func(p *discoverPolicy) { p.lenient = true }
}

// WithoutOntology leaves frontmatter ontology blocks unparsed, so no document
// carries an ontology spec and no ontology warning is logged. Documents with
// an ontology key are counted in DiscoveryResult.UnparsedOntologyBlocks.
func WithoutOntology() DiscoverOption {
	return func(p *discoverPolicy) { p.skipOntology = true }
}

func resolvePolicy(opts []DiscoverOption) discoverPolicy {
	var policy discoverPolicy
	for _, opt := range opts {
		opt(&policy)
	}
	return policy
}

// directories that never hold indexable documentation.
var alwaysPrunedDirs = map[string]bool{
	".git": true,
}

// build/dependency artifact directories pruned only under the lenient
// policy, so an explicit manifest keeps selecting exactly what it selects
// today.
var lenientPrunedDirs = map[string]bool{
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	".venv":        true,
}

func shouldPruneDir(name string, lenient bool) bool {
	if alwaysPrunedDirs[name] {
		return true
	}
	return lenient && lenientPrunedDirs[name]
}

// Discover loads configured Markdown sources, or legacy .acdc/resources when
// index is nil. A selected file that cannot be read, parsed or addressed is
// always skipped with a warning; an empty selection fails discovery unless
// WithLenientIndex is passed.
func Discover(ctx context.Context, logger *slog.Logger, cp *content.ContentProvider, index *domain.ManifestIndex, scheme string, opts ...DiscoverOption) (DiscoveryResult, error) {
	return discoverWithOps(ctx, logger, cp, index, scheme, defaultDiscoveryOps(), opts...)
}

func discoverWithOps(ctx context.Context, logger *slog.Logger, cp *content.ContentProvider, index *domain.ManifestIndex, scheme string, ops discoveryOps, opts ...DiscoverOption) (DiscoveryResult, error) {
	policy := resolvePolicy(opts)
	if index == nil {
		return discoverLegacy(ctx, logger, cp, scheme, ops, policy)
	}

	root, selected, err := selectConfiguredFiles(ctx, cp, index, ops, policy)
	if err != nil {
		return DiscoveryResult{}, err
	}
	if len(selected) == 0 {
		if policy.lenient {
			logger.Warn("Configured index matched no files", "root", root)
			return DiscoveryResult{}, nil
		}
		return DiscoveryResult{}, fmt.Errorf("configured index matched no files")
	}

	paths := make([]string, len(selected))
	for i, file := range selected {
		paths[i] = file.path
	}
	return buildCatalog(ctx, logger, root, paths, scheme, ops, policy)
}

// selectedFile is a member of the file set a Discover call would select,
// with the cheap-to-obtain filesystem attributes Fingerprint needs. It never
// carries file content: that stays exclusive to buildCatalog and
// discoverLegacy, the callers that actually read a file's bytes.
type selectedFile struct {
	path         string // canonical absolute path
	relativePath string // slash-separated, relative to root
	size         int64
	modTime      time.Time
}

// selectConfiguredFiles walks cp.ContentDir and returns, in native canonical
// path order, every regular file matching index's include/exclude patterns under
// policy. It performs every check that must fail the invocation outright --
// pattern validity, root resolution, and root-escape containment -- but
// leaves the "selected nothing" decision to the caller, since that decision
// differs between Discover (fatal unless lenient) and Fingerprint (an empty
// selection is a legitimate digest).
func selectConfiguredFiles(ctx context.Context, cp *content.ContentProvider, index *domain.ManifestIndex, ops discoveryOps, policy discoverPolicy) (string, []selectedFile, error) {
	patterns, err := validatePatterns(index.Include)
	if err != nil {
		return "", nil, err
	}
	excludes, err := validatePatterns(index.Exclude)
	if err != nil {
		return "", nil, err
	}

	root, err := ops.canonicalPath(cp.ContentDir)
	if err != nil {
		return "", nil, fmt.Errorf("resolve content directory: %w", err)
	}

	selector := &configuredSelector{
		root:     root,
		patterns: patterns,
		excludes: excludes,
		ops:      ops,
		policy:   policy,
		descent:  newDescentFilter(patterns),
	}

	if err := ops.walkDir(root, selector.walkFunc(ctx)); err != nil {
		return "", nil, err
	}

	sortSelectedFiles(selector.selected)
	return root, selector.selected, nil
}

// configuredSelector accumulates the files an index configuration selects over a
// single walk of the content directory. It is single-use and not safe for concurrent
// use: filepath.WalkDir invokes the callback sequentially.
type configuredSelector struct {
	root     string
	patterns []string
	excludes []string
	ops      discoveryOps
	policy   discoverPolicy
	descent  descentFilter
	selected []selectedFile
}

func (s *configuredSelector) walkFunc(ctx context.Context) fs.WalkDirFunc {
	return func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return s.visitDir(filePath, entry)
		}
		return s.visitFile(filePath, entry)
	}
}

// visitDir returns fs.SkipDir for directories that cannot contain a match.
func (s *configuredSelector) visitDir(filePath string, entry fs.DirEntry) error {
	if filePath == s.root {
		return nil
	}
	if shouldPruneDir(entry.Name(), s.policy.lenient) {
		return fs.SkipDir
	}

	relativeDir, err := s.ops.relativePath(s.root, filePath)
	if err != nil {
		return err
	}
	if !s.descent.allows(filepath.ToSlash(relativeDir)) {
		return fs.SkipDir
	}
	return nil
}

// visitFile appends entry to the selection when it is a regular file inside the
// content directory that the include patterns match and the exclude patterns do not.
func (s *configuredSelector) visitFile(filePath string, entry fs.DirEntry) error {
	if entry.Type()&fs.ModeSymlink != 0 {
		return nil
	}

	info, err := entry.Info()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}

	canonicalFile, err := s.ops.canonicalPath(filePath)
	if err != nil {
		return err
	}
	if !withinRoot(s.root, canonicalFile) {
		return fmt.Errorf("selected file escapes content directory: %s", filePath)
	}

	relativePath, err := s.ops.relativePath(s.root, canonicalFile)
	if err != nil {
		return err
	}
	relativePath = filepath.ToSlash(relativePath)
	if !matchesAny(s.patterns, relativePath) || matchesAny(s.excludes, relativePath) {
		return nil
	}

	s.selected = append(s.selected, selectedFile{
		path:         canonicalFile,
		relativePath: relativePath,
		size:         info.Size(),
		modTime:      info.ModTime(),
	})
	return nil
}

func discoverLegacy(ctx context.Context, logger *slog.Logger, cp *content.ContentProvider, scheme string, ops discoveryOps, policy discoverPolicy) (DiscoveryResult, error) {
	_, files, err := selectLegacyFiles(ctx, cp, ops)
	if err != nil {
		return DiscoveryResult{}, err
	}

	result := DiscoveryResult{}
	claimed := make(map[string]string, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return DiscoveryResult{}, err
		}
		raw, err := ops.readFile(file.path)
		if err != nil {
			skipSelectedFile(logger, "Skipping invalid resource file", file.relativePath, err)
			continue
		}
		parsed, err := content.ParseMarkdown(raw, content.FrontmatterRequired)
		if err != nil {
			skipSelectedFile(logger, "Skipping invalid resource file", file.relativePath, err)
			continue
		}
		name, _ := parsed.Metadata["name"].(string)
		description, _ := parsed.Metadata["description"].(string)
		if name == "" || description == "" {
			logger.Warn("Skipping document with missing metadata", "file", file.relativePath)
			continue
		}
		uri := sourceURI(scheme, file.relativePath)
		if _, err := url.Parse(uri); err != nil {
			skipSelectedFile(logger, "Skipping invalid resource file", file.relativePath, err)
			continue
		}
		if !claimSourceURI(logger, claimed, uri, file.relativePath) {
			continue
		}
		source := buildParsedSource(parsed, content.SourceOptions{
			URI: uri, FilePath: file.path, RelativePath: file.relativePath, Raw: raw,
		})
		applyOntologyPolicy(logger, policy, &result, &source, parsed.Metadata, file.relativePath)
		chunks := chunkParsedSource(source, parsed)
		result.Documents = append(result.Documents, source)
		result.Chunks = append(result.Chunks, chunks...)
		logger.Info("Loaded document", "uri", uri, "name", source.Name)
	}
	return result, nil
}

// selectLegacyFiles walks cp.ResourcesDir and returns, in native canonical
// path order, every regular Markdown file beneath it. A missing resources
// directory is not a configuration error in legacy mode -- it simply means
// there are no legacy resources -- so it yields an empty selection rather
// than propagating the stat failure.
func selectLegacyFiles(ctx context.Context, cp *content.ContentProvider, ops discoveryOps) (string, []selectedFile, error) {
	root, err := ops.canonicalPath(cp.ResourcesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, nil
		}
		return "", nil, fmt.Errorf("resolve resources root: %w", err)
	}

	var files []selectedFile
	err = ops.walkDir(root, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || !isMarkdown(filePath) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		relativePath, err := ops.relativePath(root, filePath)
		if err != nil {
			return err
		}
		files = append(files, selectedFile{
			path:         filePath,
			relativePath: filepath.ToSlash(relativePath),
			size:         info.Size(),
			modTime:      info.ModTime(),
		})
		return nil
	})
	if err != nil {
		return "", nil, err
	}

	sortSelectedFiles(files)
	return root, files, nil
}

// sortSelectedFiles orders files by native canonical path, matching the order
// each selection walk produced before it moved behind this shared helper.
// Sorting by path rather than the slash-converted relativePath matters on a
// platform whose path separator is not '/': a file directly at a directory
// boundary can compare on opposite sides of a sibling name under the two
// forms (for example "aZ.md" vs. "a\sub.md": '\' is 0x5C, so it sorts after
// 'Z' natively but "/" is 0x2F, so the slash form would sort before it).
func sortSelectedFiles(files []selectedFile) {
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
}

func buildCatalog(ctx context.Context, logger *slog.Logger, root string, files []string, scheme string, ops discoveryOps, policy discoverPolicy) (DiscoveryResult, error) {
	result := DiscoveryResult{}
	claimed := make(map[string]string, len(files))
	skipped := 0
	for _, filePath := range files {
		if err := ctx.Err(); err != nil {
			return DiscoveryResult{}, err
		}
		// A non-Markdown selection is a defect in the manifest's patterns
		// rather than in a document, so it stays fatal while every document
		// defect below does not.
		if !isMarkdown(filePath) {
			return DiscoveryResult{}, fmt.Errorf("configured index selected non-Markdown file: %s", filePath)
		}
		nativeRelativePath, err := ops.relativePath(root, filePath)
		if err != nil {
			return DiscoveryResult{}, err
		}
		relativePath := filepath.ToSlash(nativeRelativePath)

		// From here down a failure costs one document. Returning an error
		// instead would cost the whole server at startup and, mid-session,
		// freeze the catalog: Revalidate abandons an entire refresh cycle on
		// any error discovery reports, so the running server would keep
		// serving its last-known-good snapshot until the file was repaired.
		raw, err := ops.readFile(filePath)
		if err != nil {
			skipSelectedFile(logger, "Skipping unreadable configured file", relativePath, err)
			skipped++
			continue
		}
		parsed, err := content.ParseMarkdown(raw, content.FrontmatterOptional)
		if err != nil {
			skipSelectedFile(logger, "Skipping invalid configured file", relativePath, err)
			skipped++
			continue
		}
		uri := sourceURI(scheme, relativePath)
		if _, err := url.Parse(uri); err != nil {
			skipSelectedFile(logger, "Skipping unaddressable configured file", relativePath, err)
			skipped++
			continue
		}
		if !claimSourceURI(logger, claimed, uri, relativePath) {
			skipped++
			continue
		}
		source := buildParsedSource(parsed, content.SourceOptions{
			URI: uri, FilePath: filePath, RelativePath: relativePath, Raw: raw,
		})
		applyOntologyPolicy(logger, policy, &result, &source, parsed.Metadata, relativePath)
		chunks := chunkParsedSource(source, parsed)
		result.Documents = append(result.Documents, source)
		result.Chunks = append(result.Chunks, chunks...)
	}
	if skipped > 0 {
		logger.Warn("Skipped configured files that could not be indexed",
			"skipped", skipped, "indexed", len(result.Documents), "root", root)
	}
	return result, nil
}

func applyOntologyPolicy(logger *slog.Logger, policy discoverPolicy, result *DiscoveryResult, source *domain.Document, metadata map[string]any, relativePath string) {
	if !policy.skipOntology {
		attachOntology(logger, source, metadata, relativePath)
		return
	}
	if _, ok := metadata["ontology"]; ok {
		result.UnparsedOntologyBlocks++
	}
}

// attachOntology sets source.Ontology from the frontmatter's ontology block.
// An invalid block costs only the ontology: the document stays indexed as
// plain Markdown, matching the per-document skip policy of discovery.
func attachOntology(logger *slog.Logger, source *domain.Document, metadata map[string]any, relativePath string) {
	spec, warnings, err := content.ParseOntology(metadata)
	if err != nil {
		logger.Warn("Ignoring invalid ontology block", "file", relativePath, "error", err)
		return
	}
	for _, warning := range warnings {
		logger.Warn("Ontology block warning", "file", relativePath, "warning", warning)
	}
	source.Ontology = spec
}

func skipSelectedFile(logger *slog.Logger, reason, relativePath string, err error) {
	// Named relative to the root the discovery mode walked, never by base
	// name: a large corpus holds many identically named files, and the
	// operator needs to know which one to repair.
	logger.Warn(reason, "file", relativePath, "error", err)
}

func claimSourceURI(logger *slog.Logger, claimed map[string]string, uri, relativePath string) bool {
	// Both discovery modes present files in sorted canonical-path order, so
	// the document that claims a URI first is the same one on every run: the
	// document dropped here is stable across restarts, not arbitrary.
	// Dropping it also keeps the collision out of NewResourceProvider, which
	// rejects a duplicate URI outright and would otherwise take the whole
	// catalog down over two files that merely share a name.
	if owner, taken := claimed[uri]; taken {
		logger.Warn("Skipping document whose resource URI is already claimed",
			"file", relativePath, "uri", uri, "claimed_by", owner)
		return false
	}
	claimed[uri] = relativePath
	return true
}

// ParseMarkdown returns a non-nil ParsedMarkdown with an AST on success.
// The two construction helpers reject only that invalid input state, so their
// errors are unreachable after a successful parse.
func buildParsedSource(parsed *content.ParsedMarkdown, opts content.SourceOptions) domain.Document {
	source, _ := content.BuildDocument(parsed, opts)
	return source
}

func chunkParsedSource(source domain.Document, parsed *content.ParsedMarkdown) []domain.Chunk {
	chunks, _ := content.ChunkMarkdown(source, parsed)
	return chunks
}

func validatePatterns(patterns []string) ([]string, error) {
	validated := make([]string, len(patterns))
	for i, pattern := range patterns {
		normalized := strings.ReplaceAll(pattern, "\\", "/")
		if filepath.IsAbs(pattern) || path.IsAbs(normalized) || filepath.VolumeName(pattern) != "" || hasVolumePrefix(normalized) {
			return nil, fmt.Errorf("index pattern must be relative: %s", pattern)
		}
		cleaned := path.Clean(normalized)
		if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return nil, fmt.Errorf("index pattern escapes content directory: %s", pattern)
		}
		if !doublestar.ValidatePattern(normalized) {
			return nil, fmt.Errorf("invalid index pattern: %s", pattern)
		}
		validated[i] = normalized
	}
	return validated, nil
}

func hasVolumePrefix(pattern string) bool {
	return len(pattern) >= 2 && pattern[1] == ':' && ((pattern[0] >= 'a' && pattern[0] <= 'z') || (pattern[0] >= 'A' && pattern[0] <= 'Z'))
}

// canonicalPath absolutizes before resolving symlinks, so that a relative input
// resolves the working-directory prefix too. The reverse order leaves a relative
// content directory unresolved while every walked file below it -- reached as an
// absolute path -- resolves, and containment then rejects the whole selection.
func canonicalPath(filePath string) (string, error) {
	absolute, err := filepath.Abs(filePath)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func withinRoot(root, candidate string) bool {
	relativePath, err := filepath.Rel(root, candidate)
	return err == nil && relativePath != ".." && !strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) && !filepath.IsAbs(relativePath)
}

func matchesAny(patterns []string, name string) bool {
	for _, pattern := range patterns {
		matched, err := doublestar.Match(pattern, name)
		if err == nil && matched {
			return true
		}
	}
	return false
}

func isMarkdown(filePath string) bool {
	extension := strings.ToLower(filepath.Ext(filePath))
	return extension == ".md" || extension == ".markdown"
}

func sourceURI(scheme, relativePath string) string {
	withoutExtension := strings.TrimSuffix(relativePath, filepath.Ext(relativePath))
	return fmt.Sprintf("%s://%s", scheme, filepath.ToSlash(withoutExtension))
}
