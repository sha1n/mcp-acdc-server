package content

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

const ontologyKey = "ontology"

var (
	entityTypes = map[domain.EntityType]bool{
		domain.EntityModule:    true,
		domain.EntityContract:  true,
		domain.EntityInvariant: true,
		domain.EntityADR:       true,
	}
	relationTypes = map[domain.RelationType]bool{
		domain.RelationDependsOn:  true,
		domain.RelationImplements: true,
		domain.RelationGoverns:    true,
		domain.RelationConstrains: true,
		domain.RelationSupersedes: true,
	}
	knownOntologyKeys = map[string]bool{
		"id": true, "type": true, "owns": true, "utility_hub": true, "relations": true,
	}
	// Matched on every platform, not only Windows, so a corpus authored on
	// one OS keeps the same ownership rules when served from another.
	volumePrefix = regexp.MustCompile(`^[A-Za-z]:`)
)

// ParseOntology decodes and validates the `ontology:` block of frontmatter
// metadata. It returns nil with no error when the block is absent; warnings
// report ignored parts of an otherwise usable block, and an error means the
// whole block is ignored.
func ParseOntology(metadata map[string]any) (*domain.OntologySpec, []string, error) {
	raw, present := metadata[ontologyKey]
	if !present || raw == nil {
		return nil, nil, nil
	}
	block, ok := raw.(map[string]any)
	if !ok {
		return nil, []string{fmt.Sprintf("ontology block must be a mapping, got %T; ignored", raw)}, nil
	}

	var warnings []string
	for _, key := range sortedKeys(block) {
		if !knownOntologyKeys[key] {
			warnings = append(warnings, fmt.Sprintf("unknown ontology key %q ignored", key))
		}
	}

	spec, fieldWarnings, err := parseOntologyFields(block)
	if err != nil {
		return nil, nil, err
	}
	return spec, append(warnings, fieldWarnings...), nil
}

func parseOntologyFields(block map[string]any) (*domain.OntologySpec, []string, error) {
	entityType, err := parseEntityType(block["type"])
	if err != nil {
		return nil, nil, err
	}
	id, err := parseAlias(block["id"])
	if err != nil {
		return nil, nil, err
	}
	hub, err := parseUtilityHub(block["utility_hub"])
	if err != nil {
		return nil, nil, err
	}
	owns, err := parseOwns(block["owns"])
	if err != nil {
		return nil, nil, err
	}
	relations, warnings, err := parseRelations(block["relations"])
	if err != nil {
		return nil, nil, err
	}
	if len(owns) > 0 && entityType != domain.EntityModule && entityType != domain.EntityContract {
		warnings = append(warnings, fmt.Sprintf("ontology owns is only allowed on module and contract entities, ignored on %s", entityType))
		owns = nil
	}
	return &domain.OntologySpec{
		ID:         id,
		Type:       entityType,
		Owns:       owns,
		UtilityHub: hub,
		Relations:  relations,
	}, warnings, nil
}

func parseEntityType(raw any) (domain.EntityType, error) {
	if raw == nil {
		return "", fmt.Errorf("ontology type is required")
	}
	value, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("ontology type must be a string, got %T", raw)
	}
	entityType := domain.EntityType(value)
	if !entityTypes[entityType] {
		return "", fmt.Errorf("unknown ontology type %q", value)
	}
	return entityType, nil
}

func parseAlias(raw any) (string, error) {
	if raw == nil {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("ontology id must be a string, got %T", raw)
	}
	// A "://" would make the alias indistinguishable from a URI target.
	if strings.Contains(value, "://") {
		return "", fmt.Errorf("ontology id %q must not contain \"://\"", value)
	}
	return value, nil
}

func parseUtilityHub(raw any) (bool, error) {
	if raw == nil {
		return false, nil
	}
	value, ok := raw.(bool)
	if !ok {
		return false, fmt.Errorf("ontology utility_hub must be a boolean, got %T", raw)
	}
	return value, nil
}

func parseOwns(raw any) ([]string, error) {
	globs, err := stringList("owns", raw)
	if err != nil {
		return nil, err
	}
	for _, glob := range globs {
		if err := validateOwnsGlob(glob); err != nil {
			return nil, err
		}
	}
	return globs, nil
}

func validateOwnsGlob(glob string) error {
	if glob == "" {
		return fmt.Errorf("ontology owns glob must not be empty")
	}
	if strings.HasPrefix(glob, "/") || volumePrefix.MatchString(glob) {
		return fmt.Errorf("ontology owns glob %q must be relative", glob)
	}
	if slices.Contains(strings.Split(glob, "/"), "..") || strings.HasPrefix(path.Clean(glob), "..") {
		return fmt.Errorf("ontology owns glob %q must not contain \"..\"", glob)
	}
	if slices.ContainsFunc(strings.Split(glob, "/"), func(seg string) bool { return seg == "." || seg == "" }) {
		return fmt.Errorf("ontology owns glob %q must not contain \".\" or empty path segments", glob)
	}
	if !doublestar.ValidatePattern(glob) {
		return fmt.Errorf("ontology owns glob %q is not a valid pattern", glob)
	}
	return nil
}

func parseRelations(raw any) (map[domain.RelationType][]string, []string, error) {
	if raw == nil {
		return nil, nil, nil
	}
	block, ok := raw.(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("ontology relations must be a mapping, got %T", raw)
	}
	var warnings []string
	relations := make(map[domain.RelationType][]string, len(block))
	for _, key := range sortedKeys(block) {
		relationType := domain.RelationType(key)
		if !relationTypes[relationType] {
			warnings = append(warnings, fmt.Sprintf("unknown ontology relation %q ignored", key))
			continue
		}
		targets, err := parseTargets(key, block[key])
		if err != nil {
			return nil, nil, err
		}
		if len(targets) > 0 {
			relations[relationType] = targets
		}
	}
	return relations, warnings, nil
}

func parseTargets(relation string, raw any) ([]string, error) {
	targets, err := stringList("relations."+relation, raw)
	if err != nil {
		return nil, err
	}
	for _, target := range targets {
		if strings.TrimSpace(target) == "" {
			return nil, fmt.Errorf("ontology relations.%s target must not be empty", relation)
		}
	}
	sort.Strings(targets)
	return slices.Compact(targets), nil
}

// stringList decodes a YAML sequence of strings; nil yields an empty list.
func stringList(field string, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("ontology %s must be a list, got %T", field, raw)
	}
	values := make([]string, 0, len(items))
	for _, item := range items {
		value, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("ontology %s entries must be strings, got %T", field, item)
		}
		values = append(values, value)
	}
	return values, nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
