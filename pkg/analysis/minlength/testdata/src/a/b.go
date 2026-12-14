package a

// StringAliasB is a string without a MinLength.
type StringAliasB string

// StringAliasWithMinLengthB is a string with a MinLength.
// +kubebuilder:validation:MinLength:=512
type StringAliasWithMinLengthB string

type CrossFileStringSlice struct {
	// +kubebuilder:validation:MinItems:=64
	WithoutElementLength []StringAlias // want "field CrossFileStringSlice.WithoutElementLength array element type StringAlias must have a minimum length, add kubebuilder:validation:MinLength marker"

	// +kubebuilder:validation:MinItems:=64
	// +kubebuilder:validation:items:MinLength:=64
	WithElementLengthOnField []StringAlias

	// +kubebuilder:validation:MinItems:=64
	WithElementLengthOnType []StringAliasWithMinLength

	// +kubebuilder:validation:MinItems:=64
	WithRecursiveElement []RecursiveSliceA
}

type RecursiveSliceB []RecursiveSliceA
