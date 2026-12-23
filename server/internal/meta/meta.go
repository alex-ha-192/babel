package meta

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"babel/internal/epub"
	"babel/internal/plain"
)

const maxResults = 12

// Result is one suggestion, already cleaned.
type Result struct {
	Source   string // open_library or google_books
	Title    string
	Authors  []string
	Year     int
	Language string
	ISBN     string
	cover    string // URL on an allowed host, or ""
	work     string // Open Library work key, for the description
	about    string
}

// HasCover reports whether the suggestion comes with a picture.
func (r Result) HasCover() bool { return r.cover != "" }

// Client asks Open Library, and Google Books when a key is set.
type Client struct {
	g         *guard
	googleKey string
}

// New returns a client. contact is optional and goes in the User-Agent.
func New(version, contact, googleKey string) *Client {
	ua := "Babel/" + version
	if c := plain.Line(contact, 128); c != "" {
		ua += " (" + c + ")"
	}
	return &Client{g: newGuard(ua, googleKey != ""), googleKey: googleKey}
}

var workKey = regexp.MustCompile(`^/works/OL[0-9]+W$`)

func cleanAuthors(in []string) []string {
	out := []string{}
	for _, a := range in {
		if a = plain.Line(a, 256); a != "" && len(out) < 20 {
			out = append(out, a)
		}
	}
	return out
}

func year(y int) int {
	if y > 1000 && y < 3000 {
		return y
	}
	return 0
}

func (c *Client) openLibrary(ctx context.Context, q url.Values) ([]Result, error) {
	q.Set("limit", strconv.Itoa(maxResults))
	q.Set("fields", "key,title,author_name,first_publish_year,cover_i,isbn")
	b, err := c.g.get(ctx, "https://openlibrary.org/search.json?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var in struct {
		Docs []struct {
			Key     string   `json:"key"`
			Title   string   `json:"title"`
			Authors []string `json:"author_name"`
			Year    int      `json:"first_publish_year"`
			Cover   int64    `json:"cover_i"`
		} `json:"docs"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	var out []Result
	for _, d := range in.Docs {
		r := Result{Source: "open_library", Title: plain.Line(d.Title, 512), Authors: cleanAuthors(d.Authors), Year: year(d.Year)}
		if r.Title == "" || len(out) >= maxResults {
			continue
		}
		if d.Cover > 0 {
			r.cover = "https://covers.openlibrary.org/b/id/" + strconv.FormatInt(d.Cover, 10) + "-L.jpg?default=false"
		}
		if workKey.MatchString(d.Key) {
			r.work = d.Key
		}
		out = append(out, r)
	}
	return out, nil
}

func (c *Client) google(ctx context.Context, query string) ([]Result, error) {
	q := url.Values{"q": {query}, "maxResults": {strconv.Itoa(maxResults)}, "key": {c.googleKey}}
	b, err := c.g.get(ctx, "https://www.googleapis.com/books/v1/volumes?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var in struct {
		Items []struct {
			Info struct {
				Title       string   `json:"title"`
				Authors     []string `json:"authors"`
				Published   string   `json:"publishedDate"`
				Description string   `json:"description"`
				Language    string   `json:"language"`
				Images      struct {
					Thumbnail string `json:"thumbnail"`
				} `json:"imageLinks"`
			} `json:"volumeInfo"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	var out []Result
	for _, it := range in.Items {
		v := it.Info
		r := Result{Source: "google_books", Title: plain.Line(v.Title, 512), Authors: cleanAuthors(v.Authors),
			Language: epub.Language(v.Language), about: plain.Block(v.Description, 8192)}
		if len(v.Published) >= 4 {
			y, _ := strconv.Atoi(v.Published[:4])
			r.Year = year(y)
		}
		if rest, ok := strings.CutPrefix(v.Images.Thumbnail, "http://books.google.com/"); ok {
			r.cover = "https://books.google.com/" + rest
		} else if strings.HasPrefix(v.Images.Thumbnail, "https://books.google.com/") {
			r.cover = v.Images.Thumbnail
		}
		if r.Title != "" && len(out) < maxResults {
			out = append(out, r)
		}
	}
	return out, nil
}

// Search finds suggestions for a free text query.
func (c *Client) Search(ctx context.Context, query string) ([]Result, error) {
	query = plain.Line(query, 256)
	if query == "" {
		return nil, nil
	}
	out, err := c.openLibrary(ctx, url.Values{"q": {query}})
	if c.googleKey != "" && len(out) < maxResults {
		more, gerr := c.google(ctx, query)
		out = append(out, more...)
		if gerr == nil {
			err = nil
		}
	}
	return out[:min(len(out), maxResults)], err
}

// key reduces a title or name for comparison.
func key(s string) string {
	s = strings.ToLower(s)
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
	for _, a := range []string{"the ", "a ", "an "} {
		s = strings.TrimPrefix(s, a)
	}
	return s
}

func surname(name string) string {
	if before, _, ok := strings.Cut(name, ","); ok { // "Austen, Jane"
		name = before
	}
	f := strings.Fields(key(name))
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// matches accepts only an equal title and a shared author surname.
func matches(r Result, title string, authors []string) bool {
	if key(title) == "" || key(r.Title) != key(title) {
		return false
	}
	for _, a := range authors {
		for _, b := range r.Authors {
			if s := surname(a); s != "" && s == surname(b) {
				return true
			}
		}
	}
	return false
}

// Find looks a book up by ISBN, then by title and author. It returns nil when
// nothing is clearly the same book.
func (c *Client) Find(ctx context.Context, title string, authors []string, isbn string) (*Result, error) {
	if n := epub.ISBN(isbn); n != "" {
		found, err := c.openLibrary(ctx, url.Values{"isbn": {n}})
		if err != nil {
			return nil, err
		}
		// An ISBN names one book, so it needs no further agreement.
		if len(found) > 0 {
			found[0].ISBN = n
			return &found[0], nil
		}
	}
	if len(authors) == 0 {
		return nil, nil
	}
	found, err := c.openLibrary(ctx, url.Values{"title": {title}, "author": {authors[0]}})
	if err != nil {
		return nil, err
	}
	for _, r := range found {
		if matches(r, title, authors) {
			return &r, nil
		}
	}
	return nil, nil
}

// Description returns a suggestion's description, fetching it if needed.
func (c *Client) Description(ctx context.Context, r Result) string {
	if r.about != "" || r.work == "" {
		return r.about
	}
	b, err := c.g.get(ctx, "https://openlibrary.org"+r.work+".json")
	if err != nil {
		return ""
	}
	var in struct {
		Description json.RawMessage `json:"description"`
	}
	if json.Unmarshal(b, &in) != nil {
		return ""
	}
	var s string
	if json.Unmarshal(in.Description, &s) != nil {
		var o struct {
			Value string `json:"value"`
		}
		json.Unmarshal(in.Description, &o)
		s = o.Value
	}
	return plain.Block(s, 8192)
}

// Cover downloads a suggestion's picture. The bytes are untrusted.
func (c *Client) Cover(ctx context.Context, r Result) ([]byte, error) {
	if r.cover == "" {
		return nil, errBlocked
	}
	return c.g.get(ctx, r.cover)
}
