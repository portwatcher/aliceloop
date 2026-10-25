//go:build race

package ocr

// The race detector slows pixel loops several times over; timing limits in
// tests scale by this factor so they measure the algorithm, not the tool.
const timingFactor = 6
