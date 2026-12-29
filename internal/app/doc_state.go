package app

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
)

type docBlameState struct {
	blame            []git.BlameLine
	blameKey         string
	blameVersion     uint64
	blameLineCount   int
	blameReady       bool
	blameProvisional bool
	blameRevision    *ui.Signal[uint64]
	blameSeq         uint64
	blameTimer       *time.Timer
	blameCancel      context.CancelFunc
}

type docInlayState struct {
	inlayPanes        map[*editor.State]*paneInlayState
	readerCache       *readerCache
	readerRevision    *ui.Signal[uint64]
	readerSeq         uint64
	readerTimer       *time.Timer
	readerCancel      context.CancelFunc
	readerPendingVer  uint64
	readerPendingLang string
}

type docLinksState struct {
	docLinks     []docLink
	linkBufVer   uint64 // the buffer's version docLinks were built of
	linkLocal    bool   // docLinks came of the Markdown parser, not a server
	linkRevision *ui.Signal[uint64]
	linkVersion  uint64 // the buffer's version links were last asked for
	linkEpoch    uint64 // server epoch links were last asked for
	linkSeq      int
	linkTimer    *time.Timer
	linkCancel   context.CancelFunc
	linkRetry    lspRetryState
}

type docFoldState struct {
	foldRanges  map[int]int // line its range starts on -> last it hides
	foldBufVer  uint64      // the buffer's version foldRanges came of
	foldVersion uint64      // the buffer's version ranges were last asked for
	foldEpoch   uint64      // server epoch ranges were last asked for
	foldSeq     int
	foldTimer   *time.Timer
	foldCancel  context.CancelFunc
	foldRetry   lspRetryState
	foldFolder  *foldFolder          // the language's Folder, once wrapped
	semantic    *semanticHighlighter // stable semantic highlighter reused across re-wraps
}

type docLocalHistoryState struct {
	localHistoryTimer *time.Timer
	localHistoryVer   uint64
	localHistorySaved time.Time
}
