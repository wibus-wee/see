// Package e2e is the deterministic operation runtime: it sequences typed
// operations, records durable evidence, and renders run reports.
//
// Ownership is split by boundary: automation owns the MyGo transport and
// driver capabilities, process owns supervised application lifecycles, video
// owns capture and encoding, evidence owns portable artifact references, and
// ops owns concrete operation implementations.
package e2e
