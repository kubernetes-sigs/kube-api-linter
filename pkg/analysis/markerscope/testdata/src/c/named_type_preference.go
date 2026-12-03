/*
Copyright 2026 The Kubernetes Authors.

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
package c

// +kubebuilder:validation:Enum=A;B;C
type EnumOnType string

type PlainString string

type Issue148Foo struct {
	// +optional
	Bar string `json:"bar,omitempty"`
}

type NamedTypePreferenceTest struct {
	// Valid: marker on a field whose type is not a named type
	// +kubebuilder:validation:Enum=A;B;C
	ValidEnumOnString string `json:"validEnumOnString"`

	// Valid: marker declared on the type definition
	ValidEnumTyped EnumOnType `json:"validEnumTyped"`

	// Invalid: global OnTypeOnly requires the marker on the PlainString type definition
	// +kubebuilder:validation:Enum=A;B;C // want `marker "kubebuilder:validation:Enum": marker should be declared on the type definition of PlainString instead of the field`
	InvalidEnumOnNamedType PlainString `json:"invalidEnumOnNamedType"`

	// Invalid: global OnTypeOnly also applies to Format
	// +kubebuilder:validation:Format=email // want `marker "kubebuilder:validation:Format": marker should be declared on the type definition of PlainString instead of the field`
	InvalidFormatOnNamedType PlainString `json:"invalidFormatOnNamedType"`

	// Valid: field-only markers are not affected by namedTypePreference
	// +optional
	ValidOptionalOnNamedType PlainString `json:"validOptionalOnNamedType,omitempty"`

	// Valid: per-marker AllowTypeOrField overrides the global OnTypeOnly
	// +custom:flexible
	ValidFlexibleOnNamedType PlainString `json:"validFlexibleOnNamedType"`

	// Invalid: example from issue #148 - MinProperties on a field using a named struct type
	// +optional
	// +kubebuilder:validation:MinProperties=1 // want `marker "kubebuilder:validation:MinProperties": marker should be declared on the type definition of Issue148Foo instead of the field`
	Foo Issue148Foo `json:"foo,omitzero"`
}
