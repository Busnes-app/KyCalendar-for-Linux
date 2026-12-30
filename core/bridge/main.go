// Package main is the C ABI the Qt app links: one engine, JSON in and JSON out.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"unsafe"

	"github.com/Busnes-app/kycalendar-for-linux/core/engine"
)

var app = engine.New()

// KyCalCall runs one engine method. It borrows its arguments for the call only and returns a
// NUL-terminated string the caller releases with KyCalFree. It may block on the network and may
// be called from several threads.
//
//export KyCalCall
func KyCalCall(method, params *C.char) *C.char {
	in := []byte(C.GoString(params))
	defer clear(in)
	return C.CString(string(app.Call(C.GoString(method), in)))
}

// KyCalFree releases a KyCalCall answer.
//
//export KyCalFree
func KyCalFree(p *C.char) { C.free(unsafe.Pointer(p)) }

// KyCalBrand names the brand the core was built for. The caller releases it with KyCalFree.
//
//export KyCalBrand
func KyCalBrand() *C.char { return C.CString(engine.Brand) }

func main() {}
