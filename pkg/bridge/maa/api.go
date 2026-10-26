package maa

import (
	"fmt"
	"reflect"
	"unsafe"
)

// Signatures follow MaaFramework v5's public C ABI (MaaBool=u8, MaaSize=u64, IDs=i64).
type api struct {
	MaaVersion                    func() string
	MaaAdbControllerCreate        func(string, string, uint64, uint64, string, string) uintptr
	MaaWin32ControllerCreate      func(uintptr, uint64, uint64, uint64) uintptr
	MaaControllerDestroy          func(uintptr)
	MaaControllerPostConnection   func(uintptr) int64
	MaaControllerPostScreencap    func(uintptr) int64
	MaaControllerPostClick        func(uintptr, int32, int32) int64
	MaaControllerPostSwipe        func(uintptr, int32, int32, int32, int32, int32) int64
	MaaControllerPostClickKey     func(uintptr, int32) int64
	MaaControllerPostKeyDown      func(uintptr, int32) int64
	MaaControllerPostKeyUp        func(uintptr, int32) int64
	MaaControllerPostInputText    func(uintptr, string) int64
	MaaControllerStatus           func(uintptr, int64) int32
	MaaControllerCachedImage      func(uintptr, uintptr) uint8
	MaaControllerSetOption        func(uintptr, int32, unsafe.Pointer, uint64) uint8
	MaaImageBufferCreate          func() uintptr
	MaaImageBufferDestroy         func(uintptr)
	MaaImageBufferGetEncoded      func(uintptr) unsafe.Pointer
	MaaImageBufferGetEncodedSize  func(uintptr) uint64
	MaaImageBufferSetEncoded      func(uintptr, []byte, uint64) uint8
	MaaImageBufferSetRawData      func(uintptr, unsafe.Pointer, int32, int32, int32) uint8
	MaaResourceCreate             func() uintptr
	MaaResourceDestroy            func(uintptr)
	MaaResourcePostBundle         func(uintptr, string) int64
	MaaResourceStatus             func(uintptr, int64) int32
	MaaResourceOverrideImage      func(uintptr, string, uintptr) uint8
	MaaTaskerCreate               func() uintptr
	MaaTaskerDestroy              func(uintptr)
	MaaTaskerBindResource         func(uintptr, uintptr) uint8
	MaaTaskerBindController       func(uintptr, uintptr) uint8
	MaaTaskerPostRecognition      func(uintptr, string, string, uintptr) int64
	MaaTaskerStatus               func(uintptr, int64) int32
	MaaTaskerWait                 func(uintptr, int64) int32
	MaaTaskerPostStop             func(uintptr) int64
	MaaTaskerClearCache           func(uintptr) uint8
	MaaTaskerGetTaskDetail        func(uintptr, int64, uintptr, []int64, *uint64, *int32) uint8
	MaaTaskerGetNodeDetail        func(uintptr, int64, uintptr, *int64, *int64, *uint8) uint8
	MaaTaskerGetRecognitionDetail func(uintptr, int64, uintptr, uintptr, *uint8, uintptr, uintptr, uintptr, uintptr) uint8
	MaaStringBufferCreate         func() uintptr
	MaaStringBufferDestroy        func(uintptr)
	MaaStringBufferGet            func(uintptr) string
}

func loadAPI(l *library) (*api, error) {
	a := &api{}
	v := reflect.ValueOf(a).Elem()
	for i := 0; i < v.NumField(); i++ {
		name := v.Type().Field(i).Name
		if e := l.bind(name, v.Field(i).Addr().Interface()); e != nil {
			return nil, fmt.Errorf("bind %s: %w", name, e)
		}
	}
	return a, nil
}
