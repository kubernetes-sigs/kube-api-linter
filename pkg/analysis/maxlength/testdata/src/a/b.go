package a

// StringAliasB is a string without a MaxLength.
type StringAliasB string

// StringAliasWithMaxLengthB is a string with a MaxLength.
// +kubebuilder:validation:MaxLength:=512
type StringAliasWithMaxLengthB string

type CrossFileStringSlice struct {
	// +kubebuilder:validation:MaxItems:=64
	WithoutElementLength []StringAlias // want "field CrossFileStringSlice.WithoutElementLength array element type StringAlias must have a maximum length, add kubebuilder:validation:MaxLength marker"

	// +kubebuilder:validation:MaxItems:=64
	// +kubebuilder:validation:items:MaxLength:=64
	WithElementLengthOnField []StringAlias

	// +kubebuilder:validation:MaxItems:=64
	WithElementLengthOnType []StringAliasWithMaxLength

	// +kubebuilder:validation:MaxItems:=64
	WithRecursiveElement []RecursiveSliceA
}

type RecursiveSliceB []RecursiveSliceA
