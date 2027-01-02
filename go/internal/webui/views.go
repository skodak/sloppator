package webui

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// Handler is the whole UI: the mux under the guard and security headers.
//
// The selection lives in the URL of the page, /?folder=F&prompt=P&image=I&diff=V&to=V or
// /?folder=F&collection=C, /?folder=F&archive=A&item=I, or /?settings=PAGE&preset=NAME,
// so reload, back and links work. Each column is also addressable alone
// (/col/<name>?same query) for htmx to refresh it.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", staticCache(http.FileServerFS(static))))
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	p := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, s.private(h)) }
	p("GET /dlg/leave", s.handleLeaveDialog)
	p("POST /logout", s.handleLogout)
	p("POST /stop", s.handleStop)
	p("GET /events", s.handleEvents)
	p("GET /{$}", s.handleHome)
	for _, name := range []string{"folders", "prompts", "folderpage", "strip", "sources", "stage", "diff", "genrev", "collection", "collhead", "source", "arcstage", "arcstrip", "unseen", "partlabel"} {
		p("GET /col/"+name, s.section(name))
	}
	p("GET /img/{uuid}", s.handleImageFile)
	p("GET /vid/{uuid}", s.handlePlayFile)
	p("GET /aud/{uuid}", s.handlePlayFile)
	p("GET /arc/{uuid}", s.handleArchiveFile)

	p("GET /folders/{id}/settings", s.handleFolderPanel)
	p("POST /folders", s.handleFolderSave)
	p("POST /folders/{id}/move", s.handleFolderMove)
	p("GET /dlg/folder/{id}/delete", s.handleFolderDeleteDialog)
	p("POST /folders/{id}/delete", s.handleFolderDelete)

	p("POST /prompts", s.handlePromptNew)
	p("GET /images/{id}/edit", s.handleImageEditPanel)
	p("POST /images/{id}/edit", s.handleImageEdit)
	p("GET /parts/{id}/sources", s.handleSourcePick)
	p("POST /prompts/{id}/sources", s.handleSourceAdd)
	p("POST /parts/{id}/sources", s.handleSourceAdd)
	p("POST /revisions/{id}/part", s.handlePartFromRevision)
	p("POST /parts/{id}/rename", s.handlePartRename)
	p("POST /parts/{id}/move", s.handlePartMove)
	p("GET /dlg/part/{id}/rename", s.handlePartRenameDialog)
	p("GET /dlg/part/{id}/delete", s.handlePartDeleteDialog)
	p("POST /parts/{id}/delete", s.handlePartDelete)
	p("POST /sources/{id}/use", s.handleSourceUse)
	p("POST /parts/{id}/sources/use", s.handleSourcesUse)
	p("POST /sources/{id}/rename", s.handleSourceRename)
	p("POST /sources/{id}/move", s.handleSourceMove)
	p("POST /sources/{id}/replace", s.handleSourceReplace)
	p("POST /sources/{id}/delete", s.handleSourceDelete)
	p("POST /sources/{id}/frame", s.handleSourceFrame)
	p("GET /sources/{id}/info", s.handleSourceInfo)
	p("POST /sources-undo/{token}", s.handleSourceUndo)
	p("POST /draft-undo/{token}", s.handleDraftUndo)
	p("POST /revisions/{id}/restore", s.handleRevisionRestore)
	p("POST /sources-undo/{token}/forget", handleUndoForget(&s.srcUndo))
	p("GET /images/{id}/continue", s.handleContinuePanel)
	p("POST /images/{id}/continue", s.handleVideoContinue)
	p("GET /start-video", s.handleStartVideoPanel)
	p("POST /start-video", s.handleStartVideo)
	p("GET /start-image", s.handleStartVideoPanel)
	p("POST /start-image", s.handleStartVideo)
	p("GET /images/{id}/video", s.handleImageEditPanel)
	p("POST /images/{id}/video", s.handleImageEdit)
	p("GET /revisions/{id}/like", s.handleRevisionLikePanel)
	p("POST /revisions/{id}/like", s.handleRevisionLike)
	p("GET /images/{id}/like", s.handleImageLikePanel)
	p("POST /images/{id}/like", s.handleImageLike)
	p("POST /images/{id}/base", s.handleImageBase)
	p("POST /prompts/{id}", s.handlePromptUpdate)
	p("POST /prompts/{id}/preset", s.handlePromptPreset)
	p("POST /parts/{id}/draft", s.handlePromptDraft)
	p("POST /parts/{id}/save", s.handlePromptSave)
	p("POST /parts/{id}/changes", s.handlePromptChanges)
	p("POST /parts/{id}/discard", s.handlePromptDiscard)
	p("GET /col/aibar", s.aiSection)
	p("POST /settings/check", s.handleSettingsCheck)
	p("GET /dlg/models-raw", s.handleModelsRaw)
	p("POST /settings/server", s.handleSettingsServer)
	p("POST /settings/chat", s.handleSettingsChat)
	p("POST /settings/builtin", s.handleSettingsShow(func(c *config.Config, show bool) { c.HideBuiltin = !show }))
	p("POST /settings/ads", s.handleSettingsShow(func(c *config.Config, show bool) { c.HideAds = !show }))
	p("POST /settings/sizes", s.handleSettingsSizes)
	p("POST /settings/default", s.handleSettingsDefault)
	p("GET /dlg/preset/new", s.handlePresetNewDialog)
	p("POST /settings/preset/new", s.handlePresetNew)
	p("POST /settings/preset", s.handlePresetSave)
	p("GET /dlg/preset/lora", s.handleLoRARow)
	p("GET /dlg/preset/loranames", s.handleLoRANames)
	p("GET /dlg/preset/delete", s.handlePresetDeleteDialog)
	p("POST /settings/preset/delete", s.handlePresetDelete)
	p("POST /requests", s.handleRequestsSave)
	p("GET /asked/{id}", s.handleAskUses)
	p("POST /asked/{id}/save", s.handleAskSave)
	p("GET /dlg/asked/{id}/delete", s.handleAskDeleteDialog)
	p("POST /asked/{id}/delete", s.handleAskDelete)
	p("POST /parts/{id}/ai/ask", s.handleAIAsk)
	p("GET /parts/{id}/ai/suggest", s.handleAskSuggest)
	p("POST /parts/{id}/ai/describe", s.handleAIDescribe)
	p("POST /parts/{id}/ai/accept", s.handleAIAccept)
	p("POST /parts/{id}/ai/discard", s.handleAIDiscard)
	p("POST /parts/{id}/ai/retry", s.handleAIRetry)
	p("POST /parts/{id}/ai/discuss", s.handleAIDiscuss)
	p("POST /parts/{id}/ai/restore", s.handleAIRestore)
	p("GET /prompts/{id}/move", s.handlePromptMovePanel)
	p("GET /prompts/{id}/advhelp", s.handleAdvHelp)
	p("POST /prompts/{id}/move", s.handlePromptMove)
	p("POST /prompts/{id}/copy", s.handlePromptCopy)
	p("GET /dlg/prompt/{id}/delete", s.handlePromptDeleteDialog)
	p("POST /prompts/{id}/delete", s.handlePromptDelete)
	p("GET /dlg/revision/{id}/delete", s.handleRevisionDeleteDialog)
	p("POST /revisions/{id}/delete", s.handleRevisionDelete)

	p("GET /items/move", s.handleItemsMovePanel)
	p("POST /items/move", s.handleItemsMove)
	p("GET /dlg/items/delete", s.handleItemsDeleteDialog)
	p("POST /items/delete", s.handleItemsDelete)

	p("POST /collections", s.handleCollectionNew)
	p("POST /collections/{id}", s.handleCollectionRename)
	p("GET /collections/{id}/move", s.handleCollectionMovePanel)
	p("POST /collections/{id}/move", s.handleCollectionMove)
	p("GET /dlg/collection/{id}/delete", s.handleCollectionDeleteDialog)
	p("POST /collections/{id}/delete", s.handleCollectionDelete)
	p("POST /collections/{id}/images/move", s.handleCollectionImageMove)
	p("POST /collections/{id}/images/cover", s.handleCollectionCover)
	p("POST /collections/{id}/images/remove", s.handleCollectionImageRemove)
	p("POST /collections/{id}/images/restore", s.handleCollectionImageRestore)
	p("GET /collections/{id}/source", s.handleSourcePanel)
	p("POST /collections/{id}/images/put", s.handleCollectionImagePut)
	p("POST /collections/{id}/images/addall", s.handleCollectionAddAll)
	p("GET /collect", s.handleCollectPanel)
	p("POST /collect", s.handleCollect)

	p("POST /archives", s.handleArchiveNew)
	p("POST /archives/{id}", s.handleArchiveRename)
	p("GET /archives/{id}/move", s.handleArchiveMovePanel)
	p("POST /archives/{id}/move", s.handleArchiveMove)
	p("GET /dlg/archive/{id}/delete", s.handleArchiveDeleteDialog)
	p("POST /archives/{id}/delete", s.handleArchiveDelete)
	p("POST /archives/{id}/files", s.handleArchiveUpload)
	p("GET /archives/{id}/stitch", s.handleStitchPanel)
	p("POST /archives/{id}/stitch", s.handleStitch)
	p("GET /archive-files/{id}/split", s.handleSplitPanel)
	p("POST /archive-files/{id}/split", s.handleSplit)
	p("POST /archive-files/{id}/move", s.handleArchiveFileMove)
	p("GET /dlg/archive-file/{id}/delete", s.handleArchiveFileDeleteDialog)
	p("GET /dlg/archive-files/delete", s.handleArchiveFileDeleteDialog)
	p("POST /archive-files/{id}/favorite", s.handleArchiveFileFavorite)
	p("POST /archive-files/{id}/rename", s.handleArchiveFileRename)
	p("POST /archive-files/{id}/delete", s.handleArchiveFileDelete)
	p("POST /archive-files/delete", s.handleArchiveFileDelete)
	p("GET /archive-files/{id}/info", s.handleArchiveFileInfo)
	p("GET /archive-files/{id}/edit", s.handleArchiveFileEditPanel)
	p("POST /archive-files/{id}/edit", s.handleArchiveFileEdit)
	p("GET /archive-files/{id}/video", s.handleArchiveFileEditPanel)
	p("POST /archive-files/{id}/video", s.handleArchiveFileEdit)
	p("POST /archive-undo/{token}", s.handleArchiveUndo)
	p("POST /archive-undo/{token}/forget", handleUndoForget(&s.arcUndo))
	p("GET /archive-copy", s.handleArchiveCopyPanel)
	p("POST /archive-copy", s.handleArchiveCopy)

	p("GET /col/sloppit", s.handleSlopPit)
	p("GET /new/next", s.handleNewNext)
	p("POST /new/seen", s.handleNewSeen)
	p("POST /new/restore", s.handleNewRestore)
	p("GET /col/status", s.queueSection("status"))
	p("GET /col/pjobs", s.queueSection("pjobs"))
	p("GET /col/pjrun", s.queueSection("pjrun"))
	p("GET /col/pjacts", s.queueSection("pjacts"))
	p("GET /jobs/{id}/preview", s.handleJobPreview)
	p("GET /jobs/{id}/result", s.handleJobResult)
	p("POST /parts/{id}/generate", s.handlePromptGenerate)
	p("GET /dlg/image/{id}/info", s.handleImageInfo)
	p("GET /dlg/image/{id}/redraw", s.handleRedrawDialog)
	p("GET /dlg/image/{id}/estimate", s.handleRedrawEstimate)
	p("POST /images/{id}/again", s.handleImageAgain)
	p("GET /col/queuelist", s.handleQueueList)
	p("GET /col/flagged", s.pagePart("flagged"))
	p("GET /col/search", s.pagePart("search"))
	p("GET /col/chatlog", s.chatPart("chatlog"))
	p("GET /col/chatwait", s.chatPart("chatwait"))
	p("GET /col/chatmade", s.handleChatMade)
	p("GET /col/chatstarts", s.handleChatStarts)
	p("GET /col/chatllm", s.handleChatLLM)
	p("POST /chats/model", s.handleChatModel)
	p("GET /col/chatcards", s.chatPart("chatcards"))
	p("GET /mates/new", s.handleMatePanel)
	p("GET /mates/{mate}", s.handleMatePanel)
	p("POST /mates", s.handleMateSave)
	p("POST /mates/{mate}", s.handleMateSave)
	p("POST /mates/{mate}/delete", s.handleMateDelete)
	p("POST /mates-undo/{token}", s.handleMateUndo)
	p("GET /col/chatlist", s.chatPart("chatlist"))
	p("POST /chats", s.handleChatNew)
	p("POST /chats/{id}/send", s.handleChatSend)
	p("POST /chats/{id}/retry", s.handleChatRetry)
	p("POST /chats/{id}/rename", s.handleChatRename)
	p("POST /chats/{id}/pin", s.handleChatPin)
	p("GET /dlg/chat/{id}/delete", s.handleChatDeleteDialog)
	p("POST /chats/{id}/delete", s.handleChatDelete)
	p("GET /dlg/history/purge", s.handlePurgeHistoryDialog)
	p("POST /settings/purge-history", s.handlePurgeHistory)
	p("GET /col/qpage", s.pagePart("qpage"))
	p("POST /images/{id}/flag", s.handleImageFlag)
	p("GET /radio", s.handleRadio)
	p("GET /radio/songs", s.handleRadioSongs)
	p("POST /radio/{id}/heard", s.handleRadioHeard)
	p("POST /radio/{id}/more", s.handleRadioMore)
	p("POST /radio/{id}/album", s.handleRadioAlbum)
	p("POST /flags/move", s.handleFlagMove)
	p("POST /flags/set", s.handleFlagsSet)
	p("GET /flags/remake", s.handleFlagsRemakePanel)
	p("POST /flags/remake", s.handleFlagsRemake)
	p("POST /flags/clear", s.handleFlagsClear)
	p("POST /flags/restore", s.handleFlagsRestore)
	p("POST /jobs/{id}/cancel", s.handleJobCancel)
	p("POST /jobs/{id}/retry", s.handleJobRetry)
	p("POST /jobs/{id}/move", s.handleJobMove)
	p("POST /queue/clear", s.handleQueueClear)
	p("POST /queue/pause", s.handleQueuePause)
	p("POST /queue/history/clear", s.handleQueueHistoryClear)
	p("POST /prompts/{id}/cancel-queued", s.handlePromptCancelQueued)
	p("POST /jobs/requeue", s.handleJobsRequeue)

	p("POST /images/{id}/favorite", s.handleImageFavorite)
	p("GET /dlg/images/delete", s.handleImagesDeleteDialog)
	p("POST /images/delete", s.handleImagesDelete)
	p("POST /undo/{token}", s.handleUndo)
	p("POST /undo/{token}/forget", handleUndoForget(&s.undo))
	p("GET /undo/{token}/{n}", s.handleUndoThumb)
	return secureHeaders(s.guard(mux))
}

// staticCache lets the browser revalidate embedded files cheaply; they change
// only with a new binary.
func staticCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// sel is the selection read from the URL.
type sel struct {
	Folder, Prompt, Image int64
	Part                  store.PartID // the active one of the prompt, 0 when it has only one
	Parts                 string       // how the history shows its parts: partsOpen, partsFold, partsStars, partsAll
	Overview              bool         // all of the folder as a page of tiles, instead of its column and all to the right
	Tree                  bool         // the page of all folders, instead of their column and all to the right
	Collection            int64        // shown instead of a prompt
	Archive               int64        // the same
	Item                  int64        // of the archive, on the stage
	From                  int64        // the prompt beside a collection, to take images from
	Source                int64        // one of the source media of the prompt, on the stage instead of an image
	Diff, To              int64        // the revision whose page is open, and the one it is compared with (0: see revisionPage)
	View                  string       // what that page shows: a view… below, "" = what it begins with
	Spaces                bool         // its changes also show spaces and line breaks
	Settings              string       // a page of Settings (settings.go), shown instead of all that
	Preset                string       // the one of setPreset
	Queue, Flagged        bool         // the queue page or the Flagged one (flags.go), shown instead of all that
	Searching             bool         // the search page (search.go), the same
	Search                string       // what is searched for
	Chats                 bool         // the chat page (chats.go), the same
	Chat                  int64        // the chat open on it, 0 = a new one
	Voice                 string       // who answers in a new one (ai.Mate.ID), "" = to be chosen from the cards
	About                 store.PartID // what a new one is to be about
}

const (
	viewRead    = "read" // the text with its headings and lists
	viewRaw     = "raw"  // the text as it is
	viewChanges = "changes"
)

func parseSel(q url.Values) sel {
	id := func(k string) int64 {
		n, _ := strconv.ParseInt(q.Get(k), 10, 64)
		return max(n, 0)
	}
	if p := q.Get("settings"); p != "" {
		if !slices.Contains(setPages, p) {
			p = setServer
		}
		return sel{Settings: p, Preset: q.Get("preset")}
	}
	if q.Has("queue") {
		return sel{Queue: true}
	}
	if q.Has("flagged") {
		return sel{Flagged: true}
	}
	if q.Has("search") {
		return sel{Searching: true, Search: q.Get("search")}
	}
	if q.Has("chats") || q.Has("chat") {
		return sel{Chats: true, Chat: id("chat"), Voice: q.Get("personality"), About: store.PartID(id("about"))}
	}
	s := sel{Folder: id("folder"), Prompt: id("prompt"), Part: store.PartID(id("part")), Parts: partsMode(q.Get("parts")), Image: id("image"), Source: id("source"), Collection: id("collection"), Archive: id("archive"), Item: id("item"), From: id("from"), Diff: id("diff")}
	s.Overview = q.Has("all") && s.Folder != 0 && s.Prompt == 0 && s.Collection == 0 && s.Archive == 0
	s.Tree = q.Has("tree")
	if s.Tree {
		s = sel{Tree: true, Folder: s.Folder}
	}
	if s.Diff != 0 {
		s.To, s.Spaces = id("to"), q.Get("spaces") != ""
		if v := q.Get("view"); v == viewRead || v == viewRaw || v == viewChanges {
			s.View = v
		}
	}
	return s
}

// Query renders the selection back as a query string; the With* helpers
// change one part, for links. It is a template.URL because html/template
// treats any attribute named *url* (hx-push-url) or href as a URL and would
// otherwise percent-encode the whole query; the values here are encoded.
func (s sel) Query() template.URL {
	q := url.Values{}
	set := func(k string, v int64) {
		if v != 0 {
			q.Set(k, strconv.FormatInt(v, 10))
		}
	}
	set("folder", s.Folder)
	set("prompt", s.Prompt)
	set("part", int64(s.Part))
	set("image", s.Image)
	set("source", s.Source)
	set("collection", s.Collection)
	set("archive", s.Archive)
	set("item", s.Item)
	set("from", s.From)
	set("diff", s.Diff)
	set("to", s.To)
	if s.Overview {
		q.Set("all", "")
	}
	if s.Tree {
		q.Set("tree", "")
	}
	if s.Parts != "" {
		q.Set("parts", s.Parts)
	}
	if s.View != "" {
		q.Set("view", s.View)
	}
	if s.Spaces {
		q.Set("spaces", "1")
	}
	if s.Settings != "" {
		q.Set("settings", s.Settings)
	}
	if s.Preset != "" {
		q.Set("preset", s.Preset)
	}
	if s.Queue {
		q.Set("queue", "")
	}
	if s.Flagged {
		q.Set("flagged", "")
	}
	if s.Searching {
		q.Set("search", s.Search)
	}
	if s.Chats {
		if s.Chat != 0 {
			q.Set("chat", strconv.FormatInt(s.Chat, 10))
		} else {
			q.Set("chats", "")
			set("about", int64(s.About))
			if s.Voice != "" {
				q.Set("personality", s.Voice)
			}
		}
	}
	return template.URL(q.Encode())
}

// CanShow tells whether the archive has anything for the slideshow, which leaves sounds out.
func (v view) CanShow() bool {
	return slices.ContainsFunc(v.ArchiveFiles, func(f store.ArchiveFile) bool { return !f.Audio() })
}

// CanStitch tells whether the archive has another video for the one on the stage.
func (v view) CanStitch() bool {
	n := 0
	for _, f := range v.ArchiveFiles {
		if f.Video() {
			n++
		}
	}
	return n > 1
}

func (s sel) URL() string { return "/?" + string(s.Query()) }

func (s sel) WithImage(id int64) sel { s.Image, s.Source = id, 0; return s }

// WithSource shows one of the source media.
func (s sel) WithSource(id int64) sel { s.Image, s.Source = 0, id; return s.WithDiff(0) }

func (s sel) WithItem(id int64) sel { s.Item = id; return s }

// WithDiff opens the page of a revision, in the view it begins with.
func (s sel) WithDiff(id int64) sel { s.Diff, s.To, s.View, s.Spaces = id, 0, "", false; return s }

// view is what every template gets.
type view struct {
	Version string
	Epoch   string
	CSRF    string
	Open    bool // no password set: nothing to log out of
	Ads     bool // sloppator advertises itself while the queue works
	Error   string
	Sel     sel
	Presets []string
	Unseen  int

	FolderPath string // the names of it and of all above it, with "/" between
	Folders    []folderRow
	Items      []folderItem

	Collection *store.Collection // shown instead of a prompt
	Pages      []store.CollectionImage
	Source     *source // beside it

	Archive      *store.Archive // shown instead of a prompt
	ArchiveFiles []store.ArchiveFile
	Item         *store.ArchiveFile // the one on the stage
	From         *infoImage         // the image or video it is a copy of, or at least its prompt
	New          []newTile          // the row under the history

	Prompt        *store.Prompt
	Inherited     string            // the preset the prompt inherits when it sets none
	Flagged       map[int64]bool    // flagged images of the prompt
	Starred       map[int64]bool    // sources that are copies of a starred result
	FlaggedImages []flaggedItem     // the Flagged page
	Remakeable    int               // how many of them can be made again
	Colors        map[string]string // model preset name: its colour
	Revisions     []revisionItem
	OOB           bool            // the editor status comes along with another part
	Current       *store.Revision // nil: no saved text yet
	EditorText    string
	Dirty         bool
	Image         *store.Image    // the one on the stage
	Sources       store.Sources   // what the results are made from
	FitSize       string          // of a video like the image it is to begin with
	Src           *store.Source   // the one on the stage, instead of Image
	Recent        []store.Picture // offered as a source
	Heard         []store.Picture // sounds, the same for a video
	Into          int64           // the empty place it goes to, 0 = a new one
	ImageRev      string          // the label of its revision
	ImageElse     bool            // it is of another part than the active one
	Parts         []partItem      // of the prompt, if there are more than one
	Diff          *diffView

	Set *settingsView // a page of Settings

	Dialog   any                     // dialog-specific data
	hasFrame func(store.Source) bool // store.HasFrame
	Undo     string

	Queue  *queueView
	Found  *searchView   // the search page
	Chat   *chatView     // the chat page
	AI     *aiView       // the AI bar
	Sizes  []string      // size presets
	Preset config.Preset // the prompt's config
	// serverLoRAs are those the server named when it was asked last, for LoRAHelps.
	serverLoRAs []mlx.LoRA
	PresetName  string
	Size        string // the size selected: a preset or "custom"
	CustomSize  string
	Seconds     int    // of a video or sound
	CanVideo    bool   // there is a model preset for videos
	CanAudio    bool   // and one for sound effects
	CanMusic    bool   // and for music
	CanSpeech   bool   // and for speech
	Voice       string // of the next recording
	RunOOB      bool   // the model and size fields come along with a dialog
	AdvOOB      bool   // the settings of the next images come along with those
}

// folderRow is one line of the flattened folder tree.
type folderRow struct {
	store.Folder
	Depth    int
	Index    int // among its siblings
	Selected bool
	Unseen   int // in it and below
	Own      int // in it alone
	First    sel // the oldest of Unseen
	OwnFirst sel // the oldest of Own
	Kids     bool
	Shelf    *shelf // on the page of all folders
}

// shelf is what a folder shows of its items on the page of all folders.
type shelf struct {
	Items []folderItem // the first ones
	Count int
	Sel   sel
}

// shelfMost is how many: more than a wide window has room for.
const shelfMost = 40

// revisionItem is one revision in the film strip with its images.
type revisionItem struct {
	store.Revision
	Current        bool
	WhitespaceOnly bool // differs from the revision before only in whitespace
	OtherSources   bool // uses others than the revision before
	Images         []store.Image
	Waiting        []jobItem // its images to come, running or queued: tiles before Images
}

// diffView is the page of a revision.
type diffView struct {
	revisionItem
	To         *store.Revision // compared with; nil when it is the only one
	View       string          // viewRead, viewRaw or viewChanges
	HTML       template.HTML   // of viewRead and viewChanges
	Same       bool            // viewChanges: the texts are equal
	OnlySpaces bool            // viewChanges: only whitespace differs, so it is marked anyway
	Choices    []diffChoice    // to compare with
	Also       []alsoIn        // where else exactly this text is
	Sources    []selTile       // what it uses
	TwoWays    bool            // some of them are gone or replaced, and can be copied again: Restore revision asks which way
	Changed    []selTile       // viewChanges: what else is used
}

// diffChoice is a revision to compare with. Who goes back and forth between texts has the same one more than once.
type diffChoice struct {
	revisionItem
	Equal  bool // the text of the page
	SameAs int  // else the number of the first revision with its text, 0 = itself
}

type alsoIn struct {
	store.SameText
	Here bool // in this part
	URL  template.URL
}

// maxAlso is the most of them listed.
const maxAlso = 24

// sameTexts finds the other revisions with the text of the page: those of this prompt first.
func (s *Server) sameTexts(v *view) error {
	if v.Diff == nil {
		return nil
	}
	ts, err := s.st.SameTexts(v.Diff.Revision, maxAlso)
	if err != nil {
		return err
	}
	for _, t := range ts {
		a := alsoIn{SameText: t, Here: t.Prompt.ID == v.Prompt.ID && t.InPart == v.Diff.InPart}
		if a.Here {
			a.URL = v.Sel.WithDiff(t.RevisionID).Query()
		} else {
			a.URL = sel{Folder: t.FolderID, Prompt: t.Prompt.ID}.WithDiff(t.RevisionID).Query()
		}
		v.Diff.Also = append(v.Diff.Also, a)
	}
	slices.SortStableFunc(v.Diff.Also, func(a, b alsoIn) int {
		switch {
		case a.Here == b.Here:
			return 0
		case a.Here:
			return -1
		}
		return 1
	})
	return nil
}

// revisionPage fills the page of the revision v.Sel.Diff. An older one begins with its
// changes up to the current one, the current one with its text; its changes are those
// since the one before, unless another is chosen. They always read from old to new.
func (v *view) revisionPage() {
	revs := v.Revisions
	at := func(id int64) int { return slices.IndexFunc(revs, func(it revisionItem) bool { return it.ID == id }) }
	i := at(v.Sel.Diff)
	if i < 0 {
		v.Sel = v.Sel.WithDiff(0)
		return
	}
	d := &diffView{revisionItem: revs[i], View: v.Sel.View}
	to := at(v.Sel.To)
	if to < 0 || to == i {
		v.Sel.To, to = 0, 0
		if i == 0 {
			to = 1
		}
	}
	if to < len(revs) {
		d.To = &revs[to].Revision
	}
	first := map[string]int{}
	for _, it := range slices.Backward(revs) {
		if first[it.Text] == 0 {
			first[it.Text] = it.Number
		}
	}
	for _, it := range revs {
		if it.ID == d.ID {
			continue
		}
		c := diffChoice{revisionItem: it, Equal: it.Text == d.Text}
		if n := first[it.Text]; !c.Equal && n != it.Number {
			c.SameAs = n
		}
		d.Choices = append(d.Choices, c)
	}
	if d.View == "" && !d.Current {
		d.View = viewChanges
	}
	if d.View == "" || d.View == viewChanges && d.To == nil {
		d.View = viewRead
	}
	switch d.View {
	case viewRead:
		d.HTML = promptMarkdown(d.Text)
	case viewChanges:
		a, b := d.Text, d.To.Text
		if d.Number > d.To.Number {
			a, b = b, a
		}
		d.Same = a == b
		d.OnlySpaces = !d.Same && sameWords(a, b)
		d.HTML = diffHTML(a, b, v.Sel.Spaces || d.OnlySpaces)
	}
	v.Diff = d
}

func (s *Server) baseView(r *http.Request) view {
	v := view{Version: s.version, Epoch: s.epoch, CSRF: csrfToken(r), Open: s.noPassword(), Ads: !s.cfg().HideAds, Sel: parseSel(r.URL.Query()), Sizes: s.cfg().SizeList()}
	v.Colors = map[string]string{}
	info, _, _ := s.lastInfo()
	v.serverLoRAs = info.LoRAs
	v.Presets = s.cfg().PresetsFor(config.Image) // to choose from; promptView has others for a video
	v.CanVideo = len(s.cfg().PresetsFor(config.Video)) > 0
	v.CanAudio = len(s.cfg().PresetsFor(config.Audio)) > 0
	v.CanMusic = len(s.cfg().PresetsFor(config.Music)) > 0
	v.CanSpeech = len(s.cfg().PresetsFor(config.Speech)) > 0
	for name, p := range s.cfg().Presets {
		if p.Color != "" {
			v.Colors[name] = p.Color
		}
	}
	return v
}

// fullView loads everything the selection shows. A selection that names
// something gone (deleted in another tab) quietly falls back.
func (s *Server) fullView(r *http.Request) (view, error) {
	v := s.baseView(r)
	var err error
	if v.Unseen, err = s.st.UnseenTotal(); err != nil {
		return v, err
	}
	if v.Sel.Prompt != 0 {
		p, err := s.selected(&v.Sel)
		switch {
		case errors.Is(err, store.ErrNotFound):
			v.Sel.Prompt, v.Sel.Part, v.Sel.Image, v.Sel.Source, v.Sel.Diff, v.Sel.To = 0, 0, 0, 0, 0, 0
		case err != nil:
			return v, err
		default:
			v.Prompt = &p
			v.Sel.Folder = p.FolderID
		}
	}
	if v.Sel.Collection != 0 {
		c, err := s.st.Collection(v.Sel.Collection)
		switch {
		case errors.Is(err, store.ErrNotFound):
			v.Sel.Collection = 0
		case err != nil:
			return v, err
		default:
			v.Collection, v.Prompt = &c, nil
			v.Sel = sel{Folder: c.FolderID, Collection: c.ID, From: v.Sel.From}
			if v.Pages, err = s.st.CollectionImages(c.ID); err != nil {
				return v, err
			}
			if err := s.loadSource(&v); err != nil {
				return v, err
			}
		}
	}
	if v.Sel.Archive != 0 {
		a, err := s.st.Archive(v.Sel.Archive)
		switch {
		case errors.Is(err, store.ErrNotFound):
			v.Sel.Archive = 0
		case err != nil:
			return v, err
		default:
			v.Archive, v.Prompt, v.Collection = &a, nil, nil
			v.Sel = sel{Folder: a.FolderID, Archive: a.ID, Item: v.Sel.Item}
			if v.ArchiveFiles, err = s.st.ArchiveFiles(a.ID); err != nil {
				return v, err
			}
			for i := range v.ArchiveFiles { // the first one, unless another is chosen
				if f := &v.ArchiveFiles[i]; i == 0 || f.ID == v.Sel.Item {
					v.Item = f
				}
			}
			if v.Item == nil || v.Item.ID != v.Sel.Item {
				v.Sel.Item = 0
			}
			if v.Item != nil && v.Item.Origin() != nil {
				row, err := s.originRow("", *v.Item.Origin())
				if err != nil {
					return v, err
				}
				v.From = row.Image
			}
		}
	}
	all, err := s.st.AllFolders()
	if err != nil {
		return v, err
	}
	counts, err := s.st.AllFolderCounts()
	if err != nil {
		return v, err
	}
	v.Folders = flattenFolders(all, counts, v.Sel.Folder)
	if v.Sel.Tree {
		for i := range v.Folders {
			items, err := s.folderItems(v.Folders[i].ID)
			if err != nil {
				return v, err
			}
			v.Folders[i].Shelf = &shelf{Items: items[:min(len(items), shelfMost)], Count: len(items), Sel: v.Sel}
		}
	}
	if v.Sel.Folder != 0 {
		v.FolderPath, err = s.st.FolderPath(v.Sel.Folder)
		if errors.Is(err, store.ErrNotFound) {
			v.Sel = sel{Tree: v.Sel.Tree}
			v.Prompt, v.Collection, v.Archive = nil, nil, nil
		} else if err != nil {
			return v, err
		} else if v.Items, err = s.folderItems(v.Sel.Folder); err != nil {
			return v, err
		}
	}
	var promptID int64
	if v.Prompt != nil {
		if err := s.promptView(&v); err != nil {
			return v, err
		}
		promptID = v.Prompt.ID
	}
	if v.Queue, err = s.queue(false, promptID); err != nil {
		return v, err
	}
	v.placeWaiting()
	return v, nil
}

// placeWaiting gives each revision its images to come. The history is newest
// first, so they go in the reverse of the order they are made in.
func (v *view) placeWaiting() {
	revs := make([]*revisionItem, 0, len(v.Revisions))
	for i := range v.Revisions {
		revs = append(revs, &v.Revisions[i])
	}
	for _, p := range v.Parts {
		if !p.Active { // that shares its revisions with v
			for i := range p.Revisions {
				revs = append(revs, &p.Revisions[i])
			}
		}
	}
	for i := range v.Parts {
		for _, j := range v.Queue.Prompt {
			if j.Lane != store.LaneChat && j.Rev.PartID == v.Parts[i].ID {
				v.Parts[i].Waiting++
			}
		}
	}
	for _, rev := range revs {
		for _, j := range slices.Backward(v.Queue.Prompt) {
			if j.Lane != store.LaneChat && j.Rev.ID == rev.ID {
				rev.Waiting = append(rev.Waiting, j)
			}
		}
	}
}

// promptView fills the prompt columns: revisions with images, the editor
// text, the stage image and the diff.
func (s *Server) promptView(v *view) error {
	p := v.Prompt
	var err error
	presetName, err := s.effectivePreset(*p)
	if err != nil {
		return err
	}
	if preset, ok := s.cfg().Presets[presetName]; ok {
		v.Preset, v.PresetName = preset, presetName
	}
	if p.Video() || p.Audio() {
		v.Presets = s.cfg().PresetsFor(p.Media)
		if p.Video() {
			v.Sizes = gen.VideoSizes(s.cfg().SizeList())
		}
		if v.Seconds, err = s.st.LastSeconds(p.Part); err != nil {
			return err
		}
		v.setSeconds(v.Seconds)
	}
	if p.Speech() {
		var ids []string
		for _, g := range gen.Voices(v.Preset) {
			for _, x := range g.Voices {
				ids = append(ids, x.ID)
			}
		}
		voice, err := s.st.LastVoice(p.ID, ids)
		if err != nil {
			return err
		}
		v.setVoice(voice)
	}
	if !p.PresetName.Valid {
		if v.Inherited, err = s.st.InheritedPreset(p.ID); err != nil {
			return err
		}
		if v.Inherited == "" {
			v.Inherited = s.cfg().DefaultName(p.Media)
		}
	}
	revisions, err := s.st.Revisions(p.Part)
	if err != nil {
		return err
	}
	images, err := s.st.Images(p.ID)
	if err != nil {
		return err
	}
	if v.Flagged, err = s.st.FlaggedIn(p.ID); err != nil {
		return err
	}
	byRevision := map[int64][]store.Image{}
	for _, img := range images {
		byRevision[img.RevisionID] = append(byRevision[img.RevisionID], img)
	}
	v.Revisions = revisionItems(revisions, byRevision)
	if len(revisions) > 0 {
		v.Current = &revisions[0]
		v.EditorText = revisions[0].Text
	}
	if p.DraftText.Valid {
		v.EditorText = p.DraftText.String
	}
	v.Dirty = p.Dirty()
	for i := range images {
		if images[i].ID == v.Sel.Image {
			v.Image = &images[i]
		}
	}
	if v.Image == nil {
		v.Sel.Image = 0
		v.Image = newest(*p, images)
	}
	if err := s.partItems(v, byRevision); err != nil {
		return err
	}
	if v.Sources, err = s.st.Sources(p.Part); err != nil {
		return err
	}
	if v.Starred, err = s.st.StarredSources(p.ID); err != nil {
		return err
	}
	v.hasFrame = s.st.HasFrame
	for i := range v.Sources { // only the one clicked
		if x := &v.Sources[i]; x.ID == v.Sel.Source {
			v.Src = x
		}
	}
	if v.Src == nil || v.Src.ID != v.Sel.Source {
		v.Sel.Source = 0
	}
	v.revisionPage()
	if err := s.revisionSources(v); err != nil {
		return err
	}
	if err := s.sameTexts(v); err != nil {
		return err
	}
	if !p.Edits() && !p.Audio() { // an edit begins with "like the image"
		last, err := s.st.LastSize(p.ID)
		if err != nil {
			return err
		}
		if p.Video() {
			first := v.Sources.First()
			if src, ok := s.goesOn(v.Begins()); ok && !gen.SameShape(last, first.Size()) { // from a video: as big and as long
				if last == "" {
					v.setSeconds(int(src.Length.Round(time.Second).Seconds()))
				}
				last = first.Size()
			}
			v.FitSize = s.videoSize(first, v.Sources.Last())
			last = cmp.Or(last, v.FitSize)
			if n := v.FitSecs(); n != 0 {
				v.setSeconds(n)
			}
		}
		v.setSize(last, last)
	}
	if v.Image != nil {
		rev, err := s.st.Revision(v.Image.RevisionID)
		if err != nil {
			return err
		}
		v.ImageRev, v.ImageElse = rev.Label(), rev.PartID != p.Part
	}
	return s.aiView(v)
}

// Lengths are the ones to choose from for a video or sound, in seconds.
func (v view) Lengths() []int {
	if v.Prompt != nil && v.Prompt.Audio() {
		return v.Limits().Seconds()
	}
	list := []int{2, 3, 4, 5, 6, 7, 8, 12, 16, 20}
	if n := v.FitSecs(); n != 0 && !slices.Contains(list, n) {
		list = append(list, n)
		slices.Sort(list)
	}
	return list
}

// Limits are those of the model for sounds.
func (v view) Limits() gen.SoundLimits { return gen.Limits(v.Preset) }

// Heavy tells whether a video that long needs more memory than many Macs have.
func (v view) Heavy(seconds int) bool { return seconds > 8 && !v.Prompt.Audio() }

// Voices are those of the model to choose from, none while one is copied.
func (v view) Voices() []gen.VoiceGroup {
	if v.Copies() {
		return nil
	}
	return gen.Voices(v.Preset)
}

// Copies tells whether the next recording has the voice of one of the sources.
func (v view) Copies() bool { return v.CopiesVoices() && v.Sources.Sound() != nil }

// Covers tells whether the next song is a cover of one of the sources.
func (v view) Covers() bool {
	return v.Prompt.Music() && v.Limits().Covers && v.Sources.Sound() != nil
}

// CopiesVoices tells whether the model of a speech prompt can do that.
func (v view) CopiesVoices() bool { return v.Prompt.Speech() && v.Limits().Copies }

// setVoice chooses a voice of the model. One it does not have changes nothing, but for the first when there is none yet.
func (v *view) setVoice(id string) {
	for _, g := range gen.Voices(v.Preset) {
		for _, x := range g.Voices {
			if x.ID == id || v.Voice == "" {
				v.Voice = x.ID
			}
		}
	}
}

func (v *view) setSeconds(n int) {
	if v.Seconds = n; !slices.Contains(v.Lengths(), n) {
		v.Seconds = gen.DefaultSeconds
		if v.Prompt.Audio() {
			v.Seconds = v.Limits().Default
		}
	}
}

// setSize selects a size of the list, "custom" with that size, or the first one when
// there is none. "" is a choice only for an edit.
func (v *view) setSize(size, custom string) {
	v.CustomSize = ""
	switch {
	case slices.Contains(v.Sizes, size) || size == "" && v.Prompt.Edits():
		v.Size = size
	case size == "":
		v.Size = v.Sizes[0]
	default:
		v.Size, v.CustomSize = "custom", custom
	}
}

// flattenFolders orders folders depth-first, children in their manual
// order (all is already sorted by position), adding up counts from below.
func flattenFolders(all []store.Folder, counts map[int64]store.FolderCounts, selected int64) []folderRow {
	kids := map[int64][]store.Folder{}
	for _, f := range all {
		kids[f.ParentID.Int64] = append(kids[f.ParentID.Int64], f)
	}
	var out []folderRow
	var walk func(parent int64, depth int) (unseen int)
	walk = func(parent int64, depth int) (unseen int) {
		for i, f := range kids[parent] {
			at := len(out)
			c := counts[f.ID]
			out = append(out, folderRow{Folder: f, Depth: depth, Index: i, Selected: f.ID == selected})
			out[at].Own, out[at].Kids = c.Unseen, len(kids[f.ID]) > 0
			out[at].OwnFirst = sel{Folder: f.ID, Prompt: c.Prompt, Image: c.Oldest}
			out[at].Unseen = c.Unseen + walk(f.ID, depth+1)
			out[at].First = out[at].OwnFirst
			for _, below := range out[at+1:] {
				if x := below.OwnFirst; x.Image != 0 && (out[at].First.Image == 0 || x.Image < out[at].First.Image) {
					out[at].First = x
				}
			}
			unseen += out[at].Unseen
		}
		return
	}
	walk(0, 0)
	return out
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	// Nothing can be made without a model: choose the first ones, or ask.
	if r.URL.RawQuery == "" && len(s.cfg().PresetsFor(config.Image)) == 0 {
		http.Redirect(w, r, sel{Settings: setServer}.URL(), http.StatusSeeOther)
		return
	}
	// Nothing made yet: a new user lands in the first example.
	if r.URL.RawQuery == "" {
		p, ok, err := s.st.StartPrompt()
		if err != nil {
			serverError(w, err)
			return
		}
		if ok {
			http.Redirect(w, r, sel{Folder: p.FolderID, Prompt: p.ID}.URL(), http.StatusSeeOther)
			return
		}
	}
	v, err := s.fullView(r)
	if err != nil {
		serverError(w, err)
		return
	}
	// The image on the stage is the one looked at: it is marked seen, the
	// others keep their dot until they are shown. The counts are reloaded
	// so this page renders them current — it would miss its own event,
	// which fires before its stream connects — and settle tells the other
	// tabs.
	if v.Image != nil {
		_ = s.st.MarkViewed(v.Image.ID)
	}
	if s.markShown(v) {
		if v, err = s.fullView(r); err != nil {
			serverError(w, err)
			return
		}
		defer s.settle()
	}
	if v.Sel.Settings != "" {
		s.settingsView(&v)
	}
	if v.Sel.Searching && s.searchJump(w, r) {
		return
	}
	if v.Sel.Queue || v.Sel.Flagged || v.Sel.Searching || v.Sel.Chats {
		if err := s.pageView(&v); err != nil {
			serverError(w, err)
			return
		}
	}
	if err := s.loadNew(&v); err != nil {
		serverError(w, err)
		return
	}
	s.render(w, http.StatusOK, "page", v)
}

func (s *Server) section(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := s.fullView(r)
		if err != nil {
			serverError(w, err)
			return
		}
		// The stage shows an image: that is seeing it. Other tabs, the
		// prompt list and the title update from the seen event; this
		// page's strip drops the dot itself (history.js).
		// A stage that refreshes itself (HX-Trigger names the element) and
		// shows a new image only because it is the newest does not count:
		// nobody opened it, and many at once would never show as new anywhere.
		auto := r.Header.Get("HX-Trigger") == "stage" && v.Sel.Image == 0
		if name == "stage" && v.Image != nil && r.Header.Get("HX-Trigger") != "stage" {
			_ = s.st.MarkViewed(v.Image.ID)
		}
		if name == "stage" && !auto && s.markShown(v) {
			defer s.settle()
		}
		// What the page of a revision shows is known only here. Not when
		// it refreshes itself: that is no step to go back to.
		if name == "diff" && r.Header.Get("HX-Request") != "" && r.Header.Get("HX-Trigger") != "diff" {
			w.Header().Set("HX-Push-Url", v.Sel.URL())
		}
		// A mark changed what the text is for, so what is around it changes too.
		if was := r.FormValue("was"); name == "sources" && was != "" && v.Prompt != nil && was != v.Does() {
			v.RunOOB, v.OOB = true, true
			trigger2(w, "mig:ai")
			s.render(w, http.StatusOK, "sourcesdoes", v)
			return
		}
		if name == "sources" && v.Prompt != nil { // a mark can be what is unsaved
			v.OOB = true
			s.render(w, http.StatusOK, "sourcesagain", v)
			return
		}
		s.render(w, http.StatusOK, name, v)
	}
}

// Does names what the next image of the prompt is: a change of another one, or not. For a video made to a sound also how long that is,
// and the number of the part, which changes when parts are moved.
func (v view) Does() string { return v.does() + v.PartLabel() }

func (v view) does() string {
	if v.Prompt.Edits() {
		return "edit"
	}
	if v.Copies() {
		return "copyvoice"
	}
	if v.Covers() {
		return "cover"
	}
	if n := v.FitSecs(); n != 0 {
		return "tosound" + strconv.Itoa(n)
	}
	return "generate"
}

// markShown marks the image on the stage seen; true if it was new.
func (s *Server) markShown(v view) bool {
	if v.Image == nil || v.Image.Seen {
		return false
	}
	n, err := s.st.MarkImageSeen(v.Image.ID)
	return err == nil && n > 0
}

// queueSection renders a queue-only region: these refresh on every
// progress step, so they load the queue and nothing else.
func (s *Server) queueSection(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := s.baseView(r)
		q, err := s.queue(false, v.Sel.Prompt)
		if err != nil {
			serverError(w, err)
			return
		}
		v.Queue = q
		s.render(w, http.StatusOK, name, v)
	}
}

func serverError(w http.ResponseWriter, err error) {
	fmt.Fprintln(term, "sloppator:", err)
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

func (s *Server) render(w http.ResponseWriter, status int, name string, v view) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := page.ExecuteTemplate(w, name, v); err != nil {
		fmt.Fprintf(term, "sloppator: template %s: %v\n", name, err)
	}
}

var funcs = template.FuncMap{
	"colors":   func() []string { return config.Colors },
	"snippet":  snippet,
	"markdown": markdown,
	"copyIcon": func() template.HTML { return copyIcon },
	// whenText is when for a stored time (RFC 3339).
	"whenText": func(s string) string {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return s
		}
		return t.Local().Format("2 Jan 15:04")
	},
	"trim":        strings.TrimSpace,
	"slopdrip":    slopDrip,
	"undoMinutes": func() int { return int(undoTTL / time.Minute) },
	"kb": func(n int64) string {
		if n < 1<<20 {
			return fmt.Sprintf("%d kB", (n+1023)/1024)
		}
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	},
	"base":       filepath.Base,
	"cutfrom":    cutFrom,
	"args":       func(a ...any) []any { return a },
	"promptname": promptName,
	"rev":        store.RevLabel,
	"label": func(p store.PromptSummary) string {
		if p.Title != "" {
			return p.Title
		}
		if t := strings.TrimSpace(p.Latest.Text); t != "" {
			return t
		}
		if p.DraftText.Valid && strings.TrimSpace(p.DraftText.String) != "" {
			return p.DraftText.String
		}
		if p.Edits() {
			return "(new edit)"
		}
		return "(empty prompt)"
	},
	"depth": func(d int) int { return min(d, 8) },
	"since": func(rfc string) string {
		t, err := time.Parse(time.RFC3339Nano, rfc)
		if err != nil {
			return rfc
		}
		return t.Local().Format("2 Jan 15:04")
	},
	"when":       func(t time.Time) string { return t.Local().Format("2 Jan 15:04") },
	"mediaword":  store.MediaWord,
	"languages":  func() []config.Language { return config.Languages },
	"nosteps":    func(p config.Preset) bool { return gen.Limits(p).NoSteps },
	"isaudio":    func(media string) bool { return store.Image{Media: media}.Audio() },
	"videomodes": func() []config.VideoMode { return config.VideoModes },
	"hasmodes":   gen.HasModes,
	"hasdetail":  gen.TakesPictures,
	// The mode a video was made in, or the detail of its source images, "" for the usual ones.
	"slowmode": func(img store.Image) string {
		if m := mlx.VideoPipeline(img.Request); m != "" {
			return config.ModeName(m)
		}
		if d := mlx.VideoRefSize(img.Request); d != "" {
			return strings.ToLower(config.DetailName(d))
		}
		return ""
	},
	"plays": func(d time.Duration) string { return fmt.Sprintf("%.0f s", d.Seconds()) },
	"secs":  func(d time.Duration) string { return fmt.Sprintf("%.1f s", d.Seconds()) },
	// made says how a revision came to be: "edit" would pass for an edit of an image.
	"made": func(source string) string {
		if m, ok := map[string]string{"edit": "edited", "ai": "by AI", "describe": "described", "copy": "copied"}[source]; ok {
			return m
		}
		return source
	},
	"model": func(m string) string {
		if i := strings.LastIndex(m, "/"); i >= 0 {
			return m[i+1:]
		}
		return m
	},
	"sizegroups": sizeGroups,
	"dims": func(size string) []string { // "WxH", for width and height
		w, h, ok := strings.Cut(size, "x")
		if !ok {
			return nil
		}
		return []string{w, h}
	},
	// json is for hx-vals; html/template escapes it for the attribute.
	"json":   func(v any) (string, error) { b, err := json.Marshal(v); return string(b), err },
	"inc":    func(i int) int { return i + 1 },
	"deref":  func(f *float64) float64 { return *f },
	"nums":   nums,
	"derefi": func(n *int64) int64 { return *n },
	"pct": func(step, total int) int {
		if total <= 0 {
			return 0
		}
		return step * 100 / total
	},
}

// FolderAbove and FolderLeaf are the heading of the column: the parent of the folder, if any, and its own name, as
// a narrow column shortens the first before the second.
func (v view) FolderAbove() string {
	above := v.FolderPath[:max(0, strings.LastIndex(v.FolderPath, "/"))]
	return above[strings.LastIndex(above, "/")+1:]
}

func (v view) FolderLeaf() string { return v.FolderPath[max(0, strings.LastIndex(v.FolderPath, "/")):] }
