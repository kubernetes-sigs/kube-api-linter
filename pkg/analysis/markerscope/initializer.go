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
	"slices"

	"golang.org/x/tools/go/analysis"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/kube-api-linter/pkg/analysis/initializer"
	"sigs.k8s.io/kube-api-linter/pkg/analysis/registry"
)

func init() {
	registry.DefaultRegistry().RegisterLinter(Initializer())
}

// Initializer returns the AnalyzerInitializer for this
// Analyzer so that it can be added to the registry.
func Initializer() initializer.AnalyzerInitializer {
	return initializer.NewConfigurableInitializer(
		name,
		initAnalyzer,
		true,
		validateConfig,
	)
}

func initAnalyzer(cfg *MarkerScopeConfig) (*analysis.Analyzer, error) {
	return newAnalyzer(cfg), nil
}

// validateConfig validates the configuration in the MarkerScopeConfig struct.
func validateConfig(cfg *MarkerScopeConfig, fldPath *field.Path) field.ErrorList {
	if cfg == nil {
		return field.ErrorList{}
	}

	fieldErrors := validatePolicy(cfg.Policy, fldPath)
	fieldErrors = append(fieldErrors, validateNamedTypePreference(cfg.NamedTypePreference, fldPath.Child("namedTypePreference"))...)
	fieldErrors = append(fieldErrors, validateMarkers(cfg.Markers, fldPath)...)

	return fieldErrors
}

func validatePolicy(policy MarkerScopePolicy, fldPath *field.Path) field.ErrorList {
	switch policy {
	case "", MarkerScopePolicyWarn, MarkerScopePolicySuggestFix:
		return nil
	default:
		return field.ErrorList{
			field.Invalid(fldPath.Child("policy"), policy,
				fmt.Sprintf("invalid policy, must be one of: %q, %q", MarkerScopePolicyWarn, MarkerScopePolicySuggestFix)),
		}
	}
}

// validateMarkers validates the user-provided marker rules.
// Built-in marker rules cannot be overridden, and each identifier may only appear once.
func validateMarkers(rules []MarkerScopeRule, fldPath *field.Path) field.ErrorList {
	var fieldErrors field.ErrorList

	builtInRules := defaultMarkerRules()
	seen := sets.New[string]()

	for i, rule := range rules {
		markerRulePath := fldPath.Child("markers").Index(i)
		identifierPath := markerRulePath.Child("identifier")

		if rule.Identifier == "" {
			fieldErrors = append(fieldErrors, field.Required(identifierPath, "marker identifier is required"))

			continue
		}

		if seen.Has(rule.Identifier) {
			fieldErrors = append(fieldErrors, field.Duplicate(identifierPath, rule.Identifier))

			continue
		}

		seen.Insert(rule.Identifier)

		if _, ok := builtInRules[rule.Identifier]; ok {
			fieldErrors = append(fieldErrors, field.Invalid(identifierPath, rule.Identifier, "marker has a built-in scope rule and cannot be overridden"))

			continue
		}

		fieldErrors = append(fieldErrors, validateMarkerRule(rule, markerRulePath)...)
	}

	return fieldErrors
}

func validateMarkerRule(rule MarkerScopeRule, fldPath *field.Path) field.ErrorList {
	fieldErrors := field.ErrorList{}

	// Validate scope constraint
	if len(rule.Scopes) == 0 {
		return field.ErrorList{field.Required(fldPath.Child("scopes"), "scope is required")}
	}

	// Validate that each scope is a valid value
	for i, scope := range rule.Scopes {
		switch scope {
		case FieldScope, TypeScope:
			// Valid scope
		default:
			fieldErrors = append(fieldErrors, field.Invalid(fldPath.Child("scopes").Index(i), scope,
				fmt.Sprintf("invalid scope: %q (must be one of: Field, Type)", scope)))
		}
	}

	// Validate named type preference if present
	namedTypePreferencePath := fldPath.Child("namedTypePreference")
	fieldErrors = append(fieldErrors, validateNamedTypePreference(rule.NamedTypePreference, namedTypePreferencePath)...)

	if rule.NamedTypePreference == NamedTypePreferenceOnTypeOnly && !slices.Contains(rule.Scopes, TypeScope) {
		fieldErrors = append(fieldErrors, field.Invalid(namedTypePreferencePath, rule.NamedTypePreference, "OnTypeOnly requires TypeScope to be allowed"))
	}

	// Validate type constraint if present
	if rule.TypeConstraint != nil {
		fieldErrors = append(fieldErrors, validateTypeConstraint(rule.TypeConstraint, fldPath.Child("typeConstraint"))...)
	}

	return fieldErrors
}

func validateTypeConstraint(tc *TypeConstraint, fldPath *field.Path) field.ErrorList {
	if tc == nil {
		return nil
	}

	fieldErrors := field.ErrorList{}

	// Validate schema types if specified
	for i, st := range tc.AllowedSchemaTypes {
		if !isValidSchemaType(st) {
			fieldErrors = append(fieldErrors, field.Invalid(fldPath.Child("allowedSchemaTypes").Index(i), st,
				fmt.Sprintf("invalid schema type: %q", st)))
		}
	}

	// Validate element constraint recursively
	if tc.ElementConstraint != nil {
		fieldErrors = append(fieldErrors, validateTypeConstraint(tc.ElementConstraint, fldPath.Child("elementConstraint"))...)
	}

	return fieldErrors
}

func isValidSchemaType(st SchemaType) bool {
	switch st {
	case SchemaTypeInteger, SchemaTypeNumber, SchemaTypeString, SchemaTypeBoolean, SchemaTypeArray, SchemaTypeObject:
		return true
	default:
		return false
	}
}

// validateNamedTypePreference validates a namedTypePreference value.
func validateNamedTypePreference(pref NamedTypePreference, fldPath *field.Path) field.ErrorList {
	switch pref {
	case "", NamedTypePreferenceAllowTypeOrField, NamedTypePreferenceOnTypeOnly:
		return nil
	default:
		return field.ErrorList{field.Invalid(fldPath, pref, fmt.Sprintf("invalid named type preference: %q (must be one of: %q, %q)", pref, NamedTypePreferenceAllowTypeOrField, NamedTypePreferenceOnTypeOnly))}
	}
}
