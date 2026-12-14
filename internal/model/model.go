package model

// Content 是三型共用的内容主表：forum 主题、blog 文章、wiki 页面。
type Content struct {
	ID          int64  `json:"id"`
	Type        string `json:"type"`
	ParentID    int64  `json:"parent_id"`
	SortNo      int64  `json:"sort_no"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Body        string `json:"body,omitempty"`
	BodyHTML    string `json:"body_html,omitempty"`
	Format      string `json:"format"`
	AuthorID    int64  `json:"author_id"`
	AuthorName  string `json:"author_name"`
	CategoryID  int64  `json:"category_id"`
	Category    string `json:"category,omitempty"`
	Status      string `json:"status"`
	IsPinned    bool   `json:"is_pinned"`
	ViewCount   int64  `json:"view_count"`
	ReplyCount  int64  `json:"reply_count"`
	Tags        string `json:"tags"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	LastReplyAt int64  `json:"last_reply_at"`
}

// Reply 只服务 forum 的楼层。
type Reply struct {
	ID        int64  `json:"id"`
	ContentID int64  `json:"content_id"`
	Position  int64  `json:"position"`
	IsFirst   bool   `json:"is_first"`
	Body      string `json:"body,omitempty"`
	BodyHTML  string `json:"body_html,omitempty"`
	AuthorID  int64  `json:"author_id"`
	Author    string `json:"author"`
	Avatar    string `json:"avatar"`
	Invisible bool   `json:"invisible"`
	CreatedAt int64  `json:"created_at"`
}

// Revision 只服务 wiki 的版本。
type Revision struct {
	ID        int64  `json:"id"`
	ContentID int64  `json:"content_id"`
	RevNo     int64  `json:"rev_no"`
	Body      string `json:"body"`
	Format    string `json:"format"`
	EditorID  int64  `json:"editor_id"`
	Editor    string `json:"editor"`
	Comment   string `json:"comment"`
	CreatedAt int64  `json:"created_at"`
}

type Category struct {
	ID          int64  `json:"id"`
	Type        string `json:"type"`
	ParentID    int64  `json:"parent_id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
	SortNo      int64  `json:"sort_no"`
	PostCount   int64  `json:"post_count"`
	IsSystem    bool   `json:"is_system"`
}

type User struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Email     string `json:"email"`
	GroupID   int64  `json:"group_id"`
	GroupName string `json:"group_name"`
	Avatar    string `json:"avatar"`
	Status    string `json:"status"`
	EmailVerified bool `json:"email_verified"`
	CreatedAt int64  `json:"created_at"`
}

type Group struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Title        string `json:"title"`
	WikiWritable bool   `json:"wiki_writable"`
	BlogWritable bool   `json:"blog_writable"`
	IsStaff      bool   `json:"is_staff"`
}
