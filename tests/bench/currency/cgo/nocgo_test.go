//go:build !cgo

package cgo_test

import "testing"

func TestGates(t *testing.T)  { t.Skip("needs cgo") }
func TestMemory(t *testing.T) { t.Skip("needs cgo") }

func BenchmarkNumericHit(b *testing.B)  { b.Skip("needs cgo") }
func BenchmarkAlphaHit(b *testing.B)    { b.Skip("needs cgo") }
func BenchmarkNumericMiss(b *testing.B) { b.Skip("needs cgo") }
func BenchmarkAlphaMiss(b *testing.B)   { b.Skip("needs cgo") }
