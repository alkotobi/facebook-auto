//go:build desktop && darwin

package main

/*
#cgo LDFLAGS: -L${SRCDIR}/../../../../nativeView/build-go-shared -lnativeview
#cgo LDFLAGS: -Wl,-rpath,${SRCDIR}/../../../../nativeView/build-go-shared
*/
import "C"
