package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// Handler is the whole UI: the mux under the guard and security headers.
//
// The selection lives in the URL of the page, /?folder=F&prompt=P&image=I&diff=V&to=V or
// /?folder=F&collection=C, /?folder=F&archive=A, or /?settings=PAGE&model=NAME,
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
	for _, name := range []string{"folders", "prompts", "strip", "stage", "diff", "genrev", "collection", "collhead", "source", "archive", "unseen"} {
		p("GET /col/"+name, s.section(name))
	}
	p("GET /img/{uuid}", s.handleImageFile)
	p("GET /arc/{uuid}", s.handleArchiveFile)

	p("GET /dlg/folder", s.handleFolderDialog)
	p("POST /folders", s.handleFolderSave)
	p("POST /folders/{id}/move", s.handleFolderMove)
	p("GET /dlg/folder/{id}/delete", s.handleFolderDeleteDialog)
	p("POST /folders/{id}/delete", s.handleFolderDelete)

	p("POST /prompts", s.handlePromptNew)
	p("POST /prompts/{id}/start", s.handlePromptStart)
	p("POST /images/{id}/edit", s.handleImageEdit)
	p("POST /images/{id}/like", s.handleImageLike)
	p("POST /images/{id}/base", s.handleImageBase)
	p("POST /prompts/{id}", s.handlePromptUpdate)
	p("POST /prompts/{id}/config", s.handlePromptConfig)
	p("POST /prompts/{id}/draft", s.handlePromptDraft)
	p("POST /prompts/{id}/save", s.handlePromptSave)
	p("POST /dlg/prompt/{id}/changes", s.handleChangesDialog)
	p("POST /prompts/{id}/discard", s.handlePromptDiscard)
	p("GET /col/aibar", s.aiSection)
	p("POST /settings/check", s.handleSettingsCheck)
	p("GET /dlg/models-raw", s.handleModelsRaw)
	p("POST /settings/server", s.handleSettingsServer)
	p("POST /settings/chat", s.handleSettingsChat)
	p("POST /settings/builtin", s.handleSettingsShow(func(c *config.Config, show bool) { c.HideBuiltin = !show }))
	p("POST /settings/ads", s.handleSettingsShow(func(c *config.Config, show bool) { c.HideAds = !show }))
	p("POST /settings/sizes", s.handleSettingsSizes)
	p("POST /settings/default", s.handleSettingsDefault)
	p("GET /dlg/model/new", s.handleModelNewDialog)
	p("POST /settings/model/new", s.handleModelNew)
	p("POST /settings/model", s.handleModelSave)
	p("GET /dlg/model/lora", s.handleLoRARow)
	p("GET /dlg/model/delete", s.handleModelDeleteDialog)
	p("POST /settings/model/delete", s.handleModelDelete)
	p("POST /requests", s.handleRequestsSave)
	p("GET /asked/{id}", s.handleAskUses)
	p("POST /asked/{id}/save", s.handleAskSave)
	p("GET /dlg/asked/{id}/delete", s.handleAskDeleteDialog)
	p("POST /asked/{id}/delete", s.handleAskDelete)
	p("POST /prompts/{id}/ai/ask", s.handleAIAsk)
	p("GET /prompts/{id}/ai/suggest", s.handleAskSuggest)
	p("POST /prompts/{id}/ai/describe", s.handleAIDescribe)
	p("POST /prompts/{id}/ai/accept", s.handleAIAccept)
	p("POST /prompts/{id}/ai/discard", s.handleAIDiscard)
	p("POST /prompts/{id}/ai/retry", s.handleAIRetry)
	p("POST /prompts/{id}/ai/restore", s.handleAIRestore)
	p("GET /dlg/prompt/{id}/move", s.handlePromptMoveDialog)
	p("POST /prompts/{id}/move", s.handlePromptMove)
	p("POST /prompts/{id}/copy", s.handlePromptCopy)
	p("GET /dlg/prompt/{id}/delete", s.handlePromptDeleteDialog)
	p("POST /prompts/{id}/delete", s.handlePromptDelete)
	p("GET /dlg/version/{id}/prompt", s.handleVersionPromptDialog)
	p("GET /dlg/version/{id}/delete", s.handleVersionDeleteDialog)
	p("POST /versions/{id}/delete", s.handleVersionDelete)

	p("POST /collections", s.handleCollectionNew)
	p("POST /collections/{id}", s.handleCollectionRename)
	p("GET /dlg/collection/{id}/move", s.handleCollectionMoveDialog)
	p("POST /collections/{id}/move", s.handleCollectionMove)
	p("GET /dlg/collection/{id}/delete", s.handleCollectionDeleteDialog)
	p("POST /collections/{id}/delete", s.handleCollectionDelete)
	p("POST /collections/{id}/images/move", s.handleCollectionImageMove)
	p("POST /collections/{id}/images/cover", s.handleCollectionCover)
	p("POST /collections/{id}/images/remove", s.handleCollectionImageRemove)
	p("POST /collections/{id}/images/restore", s.handleCollectionImageRestore)
	p("GET /dlg/collection/{id}/source", s.handleSourceDialog)
	p("POST /collections/{id}/images/put", s.handleCollectionImagePut)
	p("POST /collections/{id}/images/addall", s.handleCollectionAddAll)
	p("GET /dlg/collect", s.handleCollectDialog)
	p("POST /collect", s.handleCollect)

	p("POST /archives", s.handleArchiveNew)
	p("POST /archives/{id}", s.handleArchiveRename)
	p("GET /dlg/archive/{id}/move", s.handleArchiveMoveDialog)
	p("POST /archives/{id}/move", s.handleArchiveMove)
	p("GET /dlg/archive/{id}/delete", s.handleArchiveDeleteDialog)
	p("POST /archives/{id}/delete", s.handleArchiveDelete)
	p("POST /archives/{id}/files", s.handleArchiveUpload)
	p("POST /archive-files/{id}/move", s.handleArchiveFileMove)
	p("GET /dlg/archive-file/{id}/delete", s.handleArchiveFileDeleteDialog)
	p("GET /dlg/archive-file/{id}/rename", s.handleArchiveFileRenameDialog)
	p("POST /archive-files/{id}/rename", s.handleArchiveFileRename)
	p("POST /archive-files/{id}/delete", s.handleArchiveFileDelete)
	p("POST /archive-files/{id}/edit", s.handleArchiveFileEdit)
	p("POST /archive-undo/{token}", s.handleArchiveUndo)
	p("POST /archive-undo/{token}/forget", s.handleArchiveUndoForget)
	p("GET /dlg/archive-copy", s.handleArchiveCopyDialog)
	p("POST /archive-copy", s.handleArchiveCopy)

	p("GET /col/status", s.queueSection("status"))
	p("GET /col/pjobs", s.queueSection("pjobs"))
	p("GET /col/pjrun", s.queueSection("pjrun"))
	p("GET /col/pjacts", s.queueSection("pjacts"))
	p("GET /col/pjwait", s.queueSection("pjwait"))
	p("GET /jobs/{id}/preview", s.handleJobPreview)
	p("GET /jobs/{id}/result", s.handleJobResult)
	p("POST /prompts/{id}/generate", s.handlePromptGenerate)
	p("POST /images/{id}/replay", s.handleImageReplay)
	p("GET /dlg/image/{id}/info", s.handleImageInfo)
	p("GET /dlg/image/{id}/redraw", s.handleRedrawDialog)
	p("GET /dlg/image/{id}/estimate", s.handleRedrawEstimate)
	p("POST /images/{id}/upscale", s.handleImageUpscale)
	p("GET /dlg/queue", s.handleQueueDialog)
	p("GET /col/flagged", s.pagePart("flagged"))
	p("GET /col/search", s.pagePart("search"))
	p("GET /col/chatlog", s.chatPart("chatlog"))
	p("GET /col/chatlist", s.chatPart("chatlist"))
	p("POST /chats", s.handleChatNew)
	p("POST /chats/{id}/send", s.handleChatSend)
	p("POST /chats/{id}/retry", s.handleChatRetry)
	p("POST /chats/{id}/rename", s.handleChatRename)
	p("GET /dlg/chat/{id}/delete", s.handleChatDeleteDialog)
	p("POST /chats/{id}/delete", s.handleChatDelete)
	p("GET /dlg/history/purge", s.handlePurgeHistoryDialog)
	p("POST /settings/purge-history", s.handlePurgeHistory)
	p("GET /col/qpage", s.pagePart("qpage"))
	p("POST /images/{id}/flag", s.handleImageFlag)
	p("POST /flags/move", s.handleFlagMove)
	p("POST /flags/set", s.handleFlagsSet)
	p("GET /dlg/flags/remake", s.handleFlagsRemakeDialog)
	p("POST /flags/remake", s.handleFlagsRemake)
	p("POST /flags/clear", s.handleFlagsClear)
	p("POST /flags/restore", s.handleFlagsRestore)
	p("POST /jobs/{id}/cancel", s.handleJobCancel)
	p("POST /jobs/{id}/retry", s.handleJobRetry)
	p("POST /jobs/{id}/move", s.handleJobMove)
	p("POST /queue/clear", s.handleQueueClear)
	p("POST /queue/history/clear", s.handleQueueHistoryClear)
	p("POST /prompts/{id}/cancel-queued", s.handlePromptCancelQueued)
	p("POST /jobs/requeue", s.handleJobsRequeue)
	p("GET /dlg/folder/{id}/batch", s.handleBatchDialog)
	p("POST /folders/{id}/batch", s.handleBatch)

	p("POST /images/{id}/favorite", s.handleImageFavorite)
	p("GET /dlg/images/delete", s.handleImagesDeleteDialog)
	p("POST /images/delete", s.handleImagesDelete)
	p("POST /undo/{token}", s.handleUndo)
	p("POST /undo/{token}/forget", s.handleUndoForget)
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
	Collection            int64  // shown instead of a prompt
	Archive               int64  // the same
	From                  int64  // the prompt beside a collection, to take images from
	Diff, To              int64  // the revision whose page is open, and the one it is compared with (0: see revisionPage)
	View                  string // what that page shows: a view… below, "" = what it begins with
	Spaces                bool   // its changes also show spaces and line breaks
	Settings              string // a page of Settings (settings.go), shown instead of all that
	Model                 string // the image model of setModel
	Queue, Flagged        bool   // the queue page or the Flagged one (flags.go), shown instead of all that
	Searching             bool   // the search page (search.go), the same
	Search                string // what is searched for
	Chats                 bool   // the chat page (chats.go), the same
	Chat                  int64  // the chat open on it, 0 = a new one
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
		return sel{Settings: p, Model: q.Get("model")}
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
		return sel{Chats: true, Chat: id("chat")}
	}
	s := sel{Folder: id("folder"), Prompt: id("prompt"), Image: id("image"), Collection: id("collection"), Archive: id("archive"), From: id("from"), Diff: id("diff")}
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
	set("image", s.Image)
	set("collection", s.Collection)
	set("archive", s.Archive)
	set("from", s.From)
	set("diff", s.Diff)
	set("to", s.To)
	if s.View != "" {
		q.Set("view", s.View)
	}
	if s.Spaces {
		q.Set("spaces", "1")
	}
	if s.Settings != "" {
		q.Set("settings", s.Settings)
	}
	if s.Model != "" {
		q.Set("model", s.Model)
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
		}
	}
	return template.URL(q.Encode())
}

func (s sel) URL() string { return "/?" + string(s.Query()) }

func (s sel) WithImage(id int64) sel { s.Image = id; return s }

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
	Configs []string
	Unseen  int

	FolderPath string
	Folders    []folderRow
	Items      []folderItem

	Collection *store.Collection // shown instead of a prompt
	Pages      []store.CollectionImage
	Source     *source // beside it

	Archive      *store.Archive // shown instead of a prompt
	ArchiveFiles []store.ArchiveFile

	Prompt        *store.Prompt
	Inherited     string            // the config the prompt inherits when it sets none
	Flagged       map[int64]bool    // flagged images of the prompt
	FlaggedImages []flaggedItem     // the Flagged page
	Remakeable    int               // of them, those that can be made again
	Colors        map[string]string // image model name: its colour
	Versions      []versionItem
	OOB           bool           // the editor status comes along with another part
	Current       *store.Version // nil: no saved text yet
	EditorText    string
	Dirty         bool
	Image         *store.Image    // the one on the stage
	Base          *store.Image    // of an edit: what the next ones start from; nil: none chosen yet
	Recent        []store.Picture // offered to a new edit
	ImageVer      int             // the number of its version
	Diff          *diffView

	Set *settingsView // a page of Settings

	Dialog any // dialog-specific data
	Undo   string

	Queue      *queueView
	Found      *searchView   // the search page
	Chat       *chatView     // the chat page
	AI         *aiView       // the AI bar
	Sizes      []string      // size presets
	Preset     config.Preset // the prompt's config
	PresetName string
	Size       string // the size selected: a preset or "custom"
	CustomSize string
	RunOOB     bool // the model and size fields come along with a dialog
	AdvOOB     bool // the advanced ones come along with those
}

// folderRow is one line of the flattened folder tree.
type folderRow struct {
	store.Folder
	Depth    int
	Index    int // among its siblings
	Selected bool
	Unseen   int // in it and below
}

// versionItem is one version in the film strip with its images.
type versionItem struct {
	store.Version
	Current        bool
	WhitespaceOnly bool // differs from the version before only in whitespace
	Images         []store.Image
}

// diffView is the page of a revision.
type diffView struct {
	versionItem
	To         *store.Version // compared with; nil when it is the only one
	View       string         // viewRead, viewRaw or viewChanges
	HTML       template.HTML  // of viewRead and viewChanges
	Same       bool           // viewChanges: the texts are equal
	OnlySpaces bool           // viewChanges: only whitespace differs, so it is marked anyway
}

// revisionPage fills the page of the revision v.Sel.Diff. An older one begins with its
// changes up to the current one, the current one with its text; its changes are those
// since the one before, unless another is chosen. They always read from old to new.
func (v *view) revisionPage() {
	revs := v.Texts()
	at := func(id int64) int { return slices.IndexFunc(revs, func(it versionItem) bool { return it.ID == id }) }
	i := at(v.Sel.Diff)
	if i < 0 {
		v.Sel = v.Sel.WithDiff(0)
		return
	}
	d := &diffView{versionItem: revs[i], View: v.Sel.View}
	to := at(v.Sel.To)
	if to < 0 || to == i {
		v.Sel.To, to = 0, 0
		if i == 0 {
			to = 1
		}
	}
	if to < len(revs) {
		d.To = &revs[to].Version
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
	for name, p := range s.cfg().Configs {
		v.Configs = append(v.Configs, name)
		if p.Color != "" {
			v.Colors[name] = p.Color
		}
	}
	sort.Strings(v.Configs)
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
		p, err := s.st.Prompt(v.Sel.Prompt)
		switch {
		case errors.Is(err, store.ErrNotFound):
			v.Sel.Prompt, v.Sel.Image, v.Sel.Diff, v.Sel.To = 0, 0, 0, 0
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
			v.Sel = sel{Folder: a.FolderID, Archive: a.ID}
			if v.ArchiveFiles, err = s.st.ArchiveFiles(a.ID); err != nil {
				return v, err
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
	if v.Sel.Folder != 0 {
		v.FolderPath, err = s.st.FolderPath(v.Sel.Folder)
		if errors.Is(err, store.ErrNotFound) {
			v.Sel = sel{}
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
	return v, nil
}

// promptView fills the prompt columns: versions with images, the editor
// text, the stage image and the diff.
func (s *Server) promptView(v *view) error {
	p := v.Prompt
	var err error
	if !p.ConfigName.Valid {
		if v.Inherited, err = s.st.InheritedConfig(p.ID); err != nil {
			return err
		}
		if v.Inherited == "" {
			v.Inherited = s.cfg().DefaultName()
		}
	}
	versions, err := s.st.Versions(p.ID)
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
	byVersion := map[int64][]store.Image{}
	for _, img := range images {
		byVersion[img.VersionID] = append(byVersion[img.VersionID], img)
	}
	for i, ver := range versions {
		it := versionItem{Version: ver, Current: i == 0, Images: byVersion[ver.ID]}
		if i+1 < len(versions) {
			prev := versions[i+1].Text
			it.WhitespaceOnly = prev != ver.Text && sameWords(prev, ver.Text)
		}
		v.Versions = append(v.Versions, it)
	}
	if len(versions) > 0 {
		v.Current = &versions[0]
		v.EditorText = versions[0].Text
	}
	if p.DraftText.Valid {
		v.EditorText, v.Dirty = p.DraftText.String, true
	}
	for i := range images {
		if images[i].ID == v.Sel.Image {
			v.Image = &images[i]
		}
	}
	if v.Image == nil {
		v.Sel.Image = 0
		if len(images) > 0 {
			v.Image = &images[0]
		}
	}
	v.revisionPage()
	cfgName, err := s.effectiveConfig(*p)
	if err != nil {
		return err
	}
	if preset, ok := s.cfg().Configs[cfgName]; ok {
		v.Preset, v.PresetName = preset, cfgName
	}
	if !p.Edits() { // an edit begins with "like the image"
		last, err := s.st.LastSize(p.ID)
		if err != nil {
			return err
		}
		v.setSize(last, last)
	} else {
		if base, err := s.st.BaseImage(*p); err == nil {
			v.Base = &base
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		} else if v.Recent, err = s.st.LastViewedPictures(recentImages); err != nil {
			return err
		}
	}
	if v.Image != nil {
		ver, err := s.st.Version(v.Image.VersionID)
		if err != nil {
			return err
		}
		v.ImageVer = ver.Number
	}
	return s.aiView(v)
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
			out[at].Unseen = c.Unseen + walk(f.ID, depth+1)
			unseen += out[at].Unseen
		}
		return
	}
	walk(0, 0)
	return out
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	// Nothing can be made without a model: choose the first ones, or ask.
	if r.URL.RawQuery == "" && len(s.cfg().Configs) == 0 {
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
	s.render(w, http.StatusOK, "page", v)
}

// reloadCounts refreshes what shows new-image counts: the title, the folder
// badges and the prompt list.
func (s *Server) reloadCounts(v *view) error {
	var err error
	if v.Unseen, err = s.st.UnseenTotal(); err != nil {
		return err
	}
	all, err := s.st.AllFolders()
	if err != nil {
		return err
	}
	counts, err := s.st.AllFolderCounts()
	if err != nil {
		return err
	}
	v.Folders = flattenFolders(all, counts, v.Sel.Folder)
	if v.Sel.Folder != 0 {
		v.Items, err = s.folderItems(v.Sel.Folder)
	}
	return err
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
		// page's strip drops the dot itself (app.js).
		// A stage that refreshes itself (HX-Trigger names the element) and
		// shows a new image only because it is the newest does not count:
		// nobody opened it, and a batch would never show as new anywhere.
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
		s.render(w, http.StatusOK, name, v)
	}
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
	fmt.Fprintln(os.Stderr, "sloppator:", err)
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

func (s *Server) render(w http.ResponseWriter, status int, name string, v view) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := page.ExecuteTemplate(w, name, v); err != nil {
		fmt.Fprintf(os.Stderr, "sloppator: template %s: %v\n", name, err)
	}
}

// funcs are the template helpers.
var funcs = template.FuncMap{
	"colors":   func() []string { return config.Colors },
	"snippet":  snippet,
	"markdown": markdown,
	// whenText is when for a stored time (RFC 3339).
	"whenText": func(s string) string {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return s
		}
		return t.Local().Format("2 Jan 15:04")
	},
	"trim":        strings.TrimSpace,
	"undoMinutes": func() int { return int(undoTTL / time.Minute) },
	"kb": func(n int64) string {
		if n < 1<<20 {
			return fmt.Sprintf("%d kB", (n+1023)/1024)
		}
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	},
	"base": filepath.Base,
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
	"when": func(t time.Time) string { return t.Local().Format("2 Jan 15:04") },
	"secs": func(d time.Duration) string { return fmt.Sprintf("%.1f s", d.Seconds()) },
	// made says how a revision came to be: "edit" would pass for an edit of an image.
	"made": func(source string) string {
		if m, ok := map[string]string{"edit": "edited", "ai": "by AI", "describe": "described", "restore": "restored", "cli": "from the command line", "copy": "copied"}[source]; ok {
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
	"derefi": func(n *int64) int64 { return *n },
	"pct": func(step, total int) int {
		if total <= 0 {
			return 0
		}
		return step * 100 / total
	},
}
