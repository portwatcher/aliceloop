package recipe

// MaaRecognition returns the pipeline form of one recognition, {type,
// param}, exactly as the generated pipeline writes it, so a recognition can
// be run on its own (the build harness probes frames with it) without a
// recipe around it. The recognition is not validated here.
func MaaRecognition(r Recognition) map[string]any {
	return Recipe{}.recognition(r)
}
