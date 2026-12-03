/*
Copyright 2025 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/
package markerscope

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/analysis"

	kalerrors "sigs.k8s.io/kube-api-linter/pkg/analysis/errors"
	"sigs.k8s.io/kube-api-linter/pkg/analysis/helpers/inspector"
	markershelper "sigs.k8s.io/kube-api-linter/pkg/analysis/helpers/markers"
	"sigs.k8s.io/kube-api-linter/pkg/analysis/utils"
	"sigs.k8s.io/kube-api-linter/pkg/markers"
)

const (
	name = "markerscope"
)

type analyzer struct {
	markerRules         map[string]MarkerScopeRule
	policy              MarkerScopePolicy
	namedTypePreference NamedTypePreference
}

// newAnalyzer creates a new analyzer.
func newAnalyzer(cfg *MarkerScopeConfig) *analysis.Analyzer {
	if cfg == nil {
		cfg = &MarkerScopeConfig{}
	}

	// Apply default configuration
	defaultConfig(cfg)

	// Built-in rules always take precedence. Config validation rejects
	// user-provided rules whose identifier matches a built-in marker.
	rules := markerRulesListToMap(cfg.Markers)
	maps.Copy(rules, defaultMarkerRules())

	a := &analyzer{
		markerRules:         rules,
		policy:              cfg.Policy,
		namedTypePreference: cfg.NamedTypePreference,
	}

	// Register all markers (both default and custom) with the markers helper
	// This must be done before the analyzer runs because the markers helper
	// analyzer needs to know about these markers
	for marker := range a.markerRules {
		markershelper.DefaultRegistry().Register(marker)
	}

	return &analysis.Analyzer{
		Name: name,
		Doc: `Validates that markers are applied in the correct scope and to compatible data types.
		This analyzer performs two levels of validation:
		1. Scope validation - ensures markers are placed on the correct location (field vs type)
		2. Type constraint validation - ensures markers are applied to compatible data types
		The analyzer includes 100+ built-in kubebuilder marker rules. You can add rules for your own
		markers using the markers configuration.
		`,
		Run:              a.run,
		Requires:         []*analysis.Analyzer{inspector.Analyzer},
		RunDespiteErrors: true,
	}
}

// markerRulesListToMap converts a list of marker rules to a map keyed by marker identifier.
func markerRulesListToMap(rules []MarkerScopeRule) map[string]MarkerScopeRule {
	result := make(map[string]MarkerScopeRule, len(rules))

	for _, rule := range rules {
		if rule.Identifier != "" {
			result[rule.Identifier] = rule
		}
	}

	return result
}

// defaultConfig applies default values to the configuration.
func defaultConfig(cfg *MarkerScopeConfig) {
	// Set default policy if not specified
	if cfg.Policy == "" {
		cfg.Policy = MarkerScopePolicySuggestFix
	}

	// Set default named type preference if not specified
	if cfg.NamedTypePreference == "" {
		cfg.NamedTypePreference = NamedTypePreferenceAllowTypeOrField
	}
}

func (a *analyzer) run(pass *analysis.Pass) (any, error) {
	inspect, ok := pass.ResultOf[inspector.Analyzer].(inspector.Inspector)
	if !ok {
		return nil, kalerrors.ErrCouldNotGetInspector
	}

	// Pre-compute type usage cache to avoid duplicate O(n) traversals
	// when building fixes for multiple markers on the same type.
	typeUsageCache := buildTypeUsageCache(pass)

	// Check field markers
	for f := range inspect.Fields() {
		a.checkFieldMarkers(pass, f.Field, f.Markers, typeUsageCache)
	}

	// Check type markers
	for t := range inspect.TypeSpecs() {
		a.checkTypeSpecMarkers(pass, t.TypeSpec, t.Markers, typeUsageCache)
	}

	return nil, nil //nolint:nilnil
}

// buildTypeUsageCache pre-computes all type usages to enable O(1) lookups.
// Returns a map from TypeSpec to all Fields that use that type.
// This avoids O(n) traversals when multiple markers on the same type need fixes.
func buildTypeUsageCache(pass *analysis.Pass) map[*ast.TypeSpec][]*ast.Field {
	// Phase 1: Build type name → TypeSpec mapping
	typeNameToSpec := make(map[string]*ast.TypeSpec)

	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			if typeSpec, ok := n.(*ast.TypeSpec); ok {
				typeNameToSpec[typeSpec.Name.Name] = typeSpec
			}

			return true
		})
	}

	// Phase 2: Find all fields that use each type
	typeUsageCache := make(map[*ast.TypeSpec][]*ast.Field)

	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			field, ok := n.(*ast.Field)
			if !ok {
				return true
			}

			typeName := extractTypeNameFromFieldType(field.Type)
			if typeName == "" {
				return true
			}

			if typeSpec, ok := typeNameToSpec[typeName]; ok {
				typeUsageCache[typeSpec] = append(typeUsageCache[typeSpec], field)
			}

			return true
		})
	}

	return typeUsageCache
}

// extractTypeNameFromFieldType extracts the type name from a field's type expression.
// Handles: Ident, *Ident, []Ident, map[K]Ident.
func extractTypeNameFromFieldType(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return extractTypeNameFromFieldType(e.X)
	case *ast.ArrayType:
		return extractTypeNameFromFieldType(e.Elt)
	case *ast.MapType:
		return extractTypeNameFromFieldType(e.Value)
	default:
		return ""
	}
}

// checkFieldMarkers checks markers on fields for violations.
func (a *analyzer) checkFieldMarkers(
	pass *analysis.Pass,
	field *ast.Field,
	markersAccess markershelper.Markers,
	typeUsageCache map[*ast.TypeSpec][]*ast.Field,
) {
	fieldMarkers := markersAccess.FieldMarkers(field)

	for marker := range utils.SortedMarkers(fieldMarkers) {
		rule, ok := a.markerRules[marker.Identifier]
		if !ok {
			// No rule defined for this marker, skip validation
			continue
		}

		a.checkAllowedScope(pass, field, marker, FieldScope, rule, typeUsageCache)

		a.checkTypeConstraintViolation(pass, field, marker, rule, fieldMarkers)
	}
}

// checkTypeSpecMarkers checks markers on a type spec for violations.
func (a *analyzer) checkTypeSpecMarkers(
	pass *analysis.Pass,
	typeSpec *ast.TypeSpec,
	markersAccess markershelper.Markers,
	typeUsageCache map[*ast.TypeSpec][]*ast.Field,
) {
	typeMarkers := markersAccess.TypeMarkers(typeSpec)

	for marker := range utils.SortedMarkers(typeMarkers) {
		rule, ok := a.markerRules[marker.Identifier]
		if !ok {
			// No rule defined for this marker, skip validation
			continue
		}

		a.checkAllowedScope(pass, typeSpec, marker, TypeScope, rule, typeUsageCache)

		a.checkTypeConstraintViolation(pass, typeSpec, marker, rule, typeMarkers)
	}
}

// reportShouldBeOnTypeDefinition reports that a marker should be on the type definition.
func (a *analyzer) reportShouldBeOnTypeDefinition(pass *analysis.Pass, field *ast.Field, marker markershelper.Marker, typeName string) {
	var fixes []analysis.SuggestedFix

	if a.policy == MarkerScopePolicySuggestFix {
		ident := utils.ExtractIdent(field.Type)
		if ident != nil {
			if fieldTypeSpec, ok := utils.LookupTypeSpec(pass, ident); ok {
				fixes = a.buildMoveToTypeDefinitionFix(pass, fieldTypeSpec, marker)
			}
		}
	}

	pass.Report(analysis.Diagnostic{
		Pos:            marker.Pos,
		End:            marker.End,
		Message:        fmt.Sprintf("marker %q: marker should be declared on the type definition of %s instead of the field", marker.Identifier, typeName),
		SuggestedFixes: fixes,
	})
}

// handleTypeConstraintValidation handles type constraint validation and reporting.
// Returns true if validation passed (or should continue checking), false if error was reported.
func (a *analyzer) handleTypeConstraintValidation(
	pass *analysis.Pass,
	goType types.Type,
	tc *TypeConstraint,
	marker markershelper.Marker,
	markerSet markershelper.MarkerSet,
) bool {
	// Check if there's a validation:Type marker that overrides the schema type
	schemaTypeOverride := getSchemaTypeFromMarker(markerSet, markers.KubebuilderTypeMarker)
	// Check if there's a validation:items:Type marker that overrides the array element schema type
	itemsSchemaTypeOverride := getSchemaTypeFromMarker(markerSet, markers.KubebuilderItemsTypeMarker)

	if err := handleTypeAgainstConstraint(goType, tc, schemaTypeOverride, itemsSchemaTypeOverride); err != nil {
		a.reportTypeConstraintViolation(pass, marker, err)
		return false
	}

	return true
}

// namedTypePreferenceFor returns the marker's own namedTypePreference,
// falling back to the global namedTypePreference when the marker does not set one.
func (a *analyzer) namedTypePreferenceFor(rule MarkerScopeRule) NamedTypePreference {
	if rule.NamedTypePreference != "" {
		return rule.NamedTypePreference
	}

	return a.namedTypePreference
}

// handleShouldBeOnTypeDefinition handles the check and reporting for markers
// that should be on type definition instead of field.
func (a *analyzer) handleShouldBeOnTypeDefinition(
	pass *analysis.Pass,
	field *ast.Field,
	marker markershelper.Marker,
	rule MarkerScopeRule,
) {
	// Only markers whose effective preference is OnTypeOnly, and that are allowed on types,
	// must be moved to the type definition.
	if a.namedTypePreferenceFor(rule) != NamedTypePreferenceOnTypeOnly || !rule.AllowsScope(TypeScope) {
		return
	}

	tv, ok := pass.TypesInfo.Types[field.Type]
	if !ok {
		return
	}

	namedType, ok := tv.Type.(*types.Named)
	if !ok {
		return
	}

	typeName := namedType.Obj().Name()
	a.reportShouldBeOnTypeDefinition(pass, field, marker, typeName)
}

// reportTypeConstraintViolation reports a type constraint violation with suggested fix to remove the marker.
func (a *analyzer) reportTypeConstraintViolation(pass *analysis.Pass, marker markershelper.Marker, err error) {
	var fixes []analysis.SuggestedFix

	if a.policy == MarkerScopePolicySuggestFix {
		fixes = []analysis.SuggestedFix{
			{
				Message: "Remove invalid marker",
				TextEdits: []analysis.TextEdit{
					{
						Pos: marker.Pos,
						End: marker.End + 1, // Include newline
					},
				},
			},
		}
	}

	pass.Report(analysis.Diagnostic{
		Pos:            marker.Pos,
		End:            marker.End,
		Message:        fmt.Sprintf("marker %q: %s", marker.Identifier, err),
		SuggestedFixes: fixes,
	})
}

// reportScopeViolation is a common function for reporting scope violations.
func (a *analyzer) reportScopeViolation(
	pass *analysis.Pass,
	marker markershelper.Marker,
	rule MarkerScopeRule,
	targetScope ScopeConstraint,
	fixes []analysis.SuggestedFix,
) {
	var message string

	if rule.AllowsScope(targetScope) {
		message = fmt.Sprintf("marker %q can only be applied to %s", marker.Identifier, targetScope.PluralName())
	}

	pass.Report(analysis.Diagnostic{
		Pos:            marker.Pos,
		End:            marker.End,
		Message:        message,
		SuggestedFixes: fixes,
	})
}

// checkTypeConstraintViolation checks and reports type constraint violations.
// Supports both *ast.Field and *ast.TypeSpec nodes.
func (a *analyzer) checkTypeConstraintViolation(
	pass *analysis.Pass,
	node ast.Node,
	marker markershelper.Marker,
	rule MarkerScopeRule,
	markerSet markershelper.MarkerSet,
) {
	// Extract types.Type based on node type
	var goType types.Type

	switch n := node.(type) {
	case *ast.Field:
		// Field-side logic: get type from field.Type
		tv, ok := pass.TypesInfo.Types[n.Type]
		if !ok {
			return
		}

		goType = tv.Type

		// Handle type constraint validation
		if !a.handleTypeConstraintValidation(pass, goType, rule.TypeConstraint, marker, markerSet) {
			return // Validation failed, error already reported
		}

		// Handle field-specific: check if marker should be on type definition
		a.handleShouldBeOnTypeDefinition(pass, n, marker, rule)

	case *ast.TypeSpec:
		// Type-side logic: get type from type spec name
		obj := pass.TypesInfo.Defs[n.Name]
		if obj == nil {
			return
		}

		typeName, ok := obj.(*types.TypeName)
		if !ok {
			return
		}

		goType = typeName.Type()

		// Handle type constraint validation
		a.handleTypeConstraintValidation(pass, goType, rule.TypeConstraint, marker, markerSet)

	default:
		return
	}
}

// handleTypeAgainstConstraint validates that a Go type satisfies the type constraint.
// If schemaTypeOverride is not empty, it will be used instead of deriving the schema type from the Go type.
// If itemsSchemaTypeOverride is not empty, it will be used for array element type checking.
func handleTypeAgainstConstraint(t types.Type, tc *TypeConstraint, schemaTypeOverride SchemaType, itemsSchemaTypeOverride SchemaType) error {
	// Get the schema type from the Go type, or use the override if provided
	schemaType := schemaTypeOverride
	if schemaType == "" {
		schemaType = getSchemaType(t)
	}

	if tc == nil {
		return nil
	}

	// Check if the schema type is allowed
	if len(tc.AllowedSchemaTypes) > 0 {
		if !slices.Contains(tc.AllowedSchemaTypes, schemaType) {
			//nolint:err113 // This is a valid error message
			return fmt.Errorf("type %s is not allowed (expected one of: %v)", schemaType, tc.AllowedSchemaTypes)
		}
	}

	// Validate element constraint for arrays/slices
	if tc.ElementConstraint != nil && schemaType == SchemaTypeArray {
		elemType := utils.Underlying(t)
		if elemType != nil {
			// Use items type override for element constraint if provided
			if err := handleTypeAgainstConstraint(elemType, tc.ElementConstraint, itemsSchemaTypeOverride, ""); err != nil {
				return fmt.Errorf("array element: %w", err)
			}
		}
	}

	return nil
}

// buildMoveToTypeDefinitionFix builds a suggested fix to move a marker to a type definition.
// Assumes the type definition exists and is valid (validation must be done by caller).
func (a *analyzer) buildMoveToTypeDefinitionFix(pass *analysis.Pass, typeSpec *ast.TypeSpec, marker markershelper.Marker) []analysis.SuggestedFix {
	var edits []analysis.TextEdit

	// Remove marker from current location (including the newline)
	edits = append(edits, analysis.TextEdit{
		Pos: marker.Pos,
		End: marker.End + 1,
	})

	// Add marker to the line before the type definition
	markerText := utils.RawMarkerLine(marker)

	file := pass.Fset.File(typeSpec.Pos())
	if file != nil {
		lineStart := file.LineStart(file.Line(typeSpec.Pos()))
		edits = append(edits, analysis.TextEdit{
			Pos:     lineStart,
			End:     lineStart,
			NewText: []byte(markerText),
		})
	}

	return []analysis.SuggestedFix{
		{
			Message:   "Move marker to type definition",
			TextEdits: edits,
		},
	}
}

// buildMoveToFieldFix builds a suggested fix to move a marker to field definitions.
// Assumes the field usages exist and are valid (validation must be done by caller).
func (a *analyzer) buildMoveToFieldFix(pass *analysis.Pass, fieldTypeSpecs []*ast.Field, marker markershelper.Marker) []analysis.SuggestedFix {
	var edits []analysis.TextEdit

	// Remove marker from current location (including the newline)
	edits = append(edits, analysis.TextEdit{
		Pos: marker.Pos,
		End: marker.End + 1,
	})

	// Add marker to each field usage
	for _, fieldTypeSpec := range fieldTypeSpecs {
		markerText := utils.RawMarkerLine(marker)

		file := pass.Fset.File(fieldTypeSpec.Pos())
		if file != nil {
			lineStart := file.LineStart(file.Line(fieldTypeSpec.Pos()))
			edits = append(edits, analysis.TextEdit{
				Pos:     lineStart,
				End:     lineStart,
				NewText: []byte(markerText),
			})
		}
	}

	return []analysis.SuggestedFix{
		{
			Message:   "Move marker to field definition",
			TextEdits: edits,
		},
	}
}

// buildFieldToTypeFix builds a fix to move a marker from field to type definition.
func (a *analyzer) buildFieldToTypeFix(
	pass *analysis.Pass,
	field *ast.Field,
	marker markershelper.Marker,
) []analysis.SuggestedFix {
	ident := utils.ExtractIdent(field.Type)
	if ident == nil {
		return nil
	}

	typeSpec, ok := utils.LookupTypeSpec(pass, ident)
	if !ok {
		return nil
	}

	return a.buildMoveToTypeDefinitionFix(pass, typeSpec, marker)
}

// buildTypeToFieldFix builds a fix to move a marker from type to field usages.
func (a *analyzer) buildTypeToFieldFix(
	pass *analysis.Pass,
	typeSpec *ast.TypeSpec,
	marker markershelper.Marker,
	typeUsageCache map[*ast.TypeSpec][]*ast.Field,
) []analysis.SuggestedFix {
	fieldTypeSpecs, ok := typeUsageCache[typeSpec]
	if !ok || len(fieldTypeSpecs) == 0 {
		return nil
	}

	return a.buildMoveToFieldFix(pass, fieldTypeSpecs, marker)
}

// buildScopeViolationFix builds fixes for scope violations.
// Returns suggested fixes if they can be built, nil otherwise.
func (a *analyzer) buildScopeViolationFix(
	pass *analysis.Pass,
	node ast.Node,
	marker markershelper.Marker,
	appliedScope ScopeConstraint,
	targetScope ScopeConstraint,
	rule MarkerScopeRule,
	typeUsageCache map[*ast.TypeSpec][]*ast.Field,
) []analysis.SuggestedFix {
	// Only build fix if policy allows
	if a.policy != MarkerScopePolicySuggestFix {
		return nil
	}

	// Only build fix if target scope is allowed
	if !rule.AllowsScope(targetScope) {
		return nil
	}

	// Build fix based on scope transition
	switch {
	case appliedScope == FieldScope && targetScope == TypeScope:
		// Moving from field to type
		field, ok := node.(*ast.Field)
		if !ok {
			return nil
		}

		return a.buildFieldToTypeFix(pass, field, marker)
	case appliedScope == TypeScope && targetScope == FieldScope:
		// Moving from type to field
		typeSpec, ok := node.(*ast.TypeSpec)
		if !ok {
			return nil
		}

		return a.buildTypeToFieldFix(pass, typeSpec, marker, typeUsageCache)
	}

	return nil
}

// handleScopeViolation handles scope violations by building fixes and reporting.
func (a *analyzer) handleScopeViolation(
	pass *analysis.Pass,
	node ast.Node,
	marker markershelper.Marker,
	appliedScope ScopeConstraint,
	rule MarkerScopeRule,
	typeUsageCache map[*ast.TypeSpec][]*ast.Field,
) {
	// Determine the target scope for fix based on allowed scopes
	var targetScope ScopeConstraint

	switch appliedScope {
	case FieldScope:
		targetScope = TypeScope
	case TypeScope:
		targetScope = FieldScope
	default:
		// This should never happen, but just in case
		return
	}

	// Build fixes if possible (targetScope will be empty if no valid fix target)
	fixes := a.buildScopeViolationFix(pass, node, marker, appliedScope, targetScope, rule, typeUsageCache)

	// Report the violation
	a.reportScopeViolation(pass, marker, rule, targetScope, fixes)
}

// checkAllowedScope checks if a marker is applied to an allowed scope and reports violations.
func (a *analyzer) checkAllowedScope(
	pass *analysis.Pass,
	node ast.Node,
	marker markershelper.Marker,
	appliedScope ScopeConstraint,
	rule MarkerScopeRule,
	typeUsageCache map[*ast.TypeSpec][]*ast.Field,
) {
	// Check if applied scope is allowed
	if rule.AllowsScope(appliedScope) {
		// Applied scope is allowed, no violation
		return
	}

	// Handle the violation (build + report)
	a.handleScopeViolation(pass, node, marker, appliedScope, rule, typeUsageCache)
}
