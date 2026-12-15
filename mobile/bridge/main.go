//go:build cgo

// Package main provides a process-local C ABI. No management socket or
// externally reachable control service is created by the mobile client.
package main

/*
#include <stdlib.h>
#include <stdint.h>
*/
import "C"

import (
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/gswxy/frp.hk/mobile/core"
)

var engine atomic.Pointer[core.Engine]
var lifecycle sync.Mutex

//export MeshOpen
func MeshOpen(dir *C.char) C.int {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	if engine.Load() != nil {
		return 0
	}
	e, err := core.New(C.GoString(dir))
	if err != nil {
		return -1
	}
	engine.Store(e)
	return 0
}

//export MeshEnroll
func MeshEnroll(server, token, pin, name *C.char) C.int {
	e := engine.Load()
	if e == nil || e.Enroll(C.GoString(server), C.GoString(token), C.GoString(pin), C.GoString(name)) != nil {
		return -1
	}
	return 0
}

//export MeshStart
func MeshStart() C.int {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	if e := engine.Load(); e != nil && e.Start() == nil {
		return 0
	}
	return -1
}

//export MeshStop
func MeshStop() {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	if e := engine.Load(); e != nil {
		e.Stop()
	}
}

//export MeshClose
func MeshClose() {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	if e := engine.Swap(nil); e != nil {
		e.Close()
	}
}

//export MeshStatus
func MeshStatus() *C.char {
	if e := engine.Load(); e != nil {
		return C.CString(e.Status())
	}
	return C.CString("{}")
}

//export MeshWrite
func MeshWrite(ptr unsafe.Pointer, n C.int) C.int {
	e := engine.Load()
	if e == nil || ptr == nil || n < 20 || n > 65535 {
		return -1
	}
	if err := e.WritePacket(C.GoBytes(ptr, n)); err != nil {
		return -1
	}
	return n
}

//export MeshRead
func MeshRead(ptr unsafe.Pointer, capacity C.int, timeout C.int) C.int {
	e := engine.Load()
	if e == nil || ptr == nil || capacity < 20 || capacity > 65535 || timeout < 0 || timeout > 1000 {
		return -1
	}
	packet, err := e.ReadPacket(int(timeout))
	if err != nil || len(packet) > int(capacity) {
		return -1
	}
	return C.int(copy(unsafe.Slice((*byte)(ptr), int(capacity)), packet))
}

func main() {}
