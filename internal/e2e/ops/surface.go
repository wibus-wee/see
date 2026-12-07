package ops

import (
	e2ecore "see/internal/e2e"
	"see/internal/e2e/automation"
	"see/internal/e2e/evidence"
	"see/internal/e2e/process"
	"see/internal/e2e/video"
)

// This file is the operation authoring surface: aliases keep operation
// implementations focused on behavior while the named owning packages retain
// the implementations and invariants behind each type.

type OperationContext = e2ecore.OperationContext
type ArtifactRef = evidence.ArtifactRef

type Window = automation.Window
type Tree = automation.Tree
type Node = automation.Node
type ActRequest = automation.ActRequest
type InputEvent = automation.InputEvent
type NodeQuery = automation.NodeQuery
type Image = automation.Image

type ProcessSpec = process.ProcessSpec
type LaunchResult = process.LaunchResult
type KillResult = process.KillResult
type RelaunchResult = process.RelaunchResult
type ProcessSupervisor = process.ProcessSupervisor

type VideoSpec = video.VideoSpec
type VideoStartResult = video.VideoStartResult
type VideoResult = video.VideoResult
