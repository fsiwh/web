package view

import (
	"net/url"
	"strconv"
)

type PaginationItem struct {
	Number            int
	URL               string
	Current, Ellipsis bool
}

type numberedNavigation struct {
	Previous, Next, Label, Class, Ellipsis string
	Items                                  []PaginationItem
	HTMX                                   bool
}

func (a AdminPage) UserNavigation() numberedNavigation {
	return numberedNavigation{a.PreviousURL, a.NextURL, "Benutzerseiten", "app-user-pagination", "…", a.Pagination(), false}
}

func (m MediaPage) AlbumNavigation() numberedNavigation {
	p := numberedNavigation{Previous: m.Previous, Next: m.Next, Label: "Albumseiten", Class: "app-media-pagination", Ellipsis: "⋯"}
	for _, page := range m.PageNumbers {
		p.Items = append(p.Items, PaginationItem{Number: page, URL: m.Album.PageURL(page), Current: page == m.Page, Ellipsis: page == 0})
	}
	return p
}

func (e ExamsPage) ResultNavigation() numberedNavigation {
	return numberedNavigation{e.PreviousURL(), e.NextURL(), "Ergebnisseiten", "", "⋯", e.Pagination(), true}
}

func paginationItems(page, pages int, pageURL func(int) string) []PaginationItem {
	var result []PaginationItem
	var previous int
	for number := 1; number <= pages; number++ {
		if number != 1 && number != pages && (number < page-1 || number > page+1) {
			continue
		}
		if number-previous == 2 {
			skipped := previous + 1
			result = append(result, PaginationItem{Number: skipped, URL: pageURL(skipped)})
		} else if number-previous > 2 {
			result = append(result, PaginationItem{Ellipsis: true})
		}
		result = append(result, PaginationItem{Number: number, URL: pageURL(number), Current: number == page})
		previous = number
	}
	return result
}

const ExamsPageSize = 20

func MediaPageNumbers(page, pages int) []int {
	var numbers []int
	for number := 1; number <= pages; number++ {
		if pages <= 7 || number == 1 || number == pages || (number >= page-1 && number <= page+1) || (page <= 4 && number < page) || (page >= pages-3 && number > page) {
			if len(numbers) > 0 && number-numbers[len(numbers)-1] > 1 {
				numbers = append(numbers, 0)
			}
			numbers = append(numbers, number)
		}
	}
	return numbers
}

type ListPagination struct {
	Page, Pages, Total int
	Path               string
	Query              url.Values
}

func (p ListPagination) PageURL(n int) string {
	q := url.Values{}
	for k, v := range p.Query {
		q[k] = append([]string(nil), v...)
	}
	q.Del("page")
	if n > 1 {
		q.Set("page", strconv.Itoa(n))
	}
	if len(q) == 0 {
		return p.Path
	}
	return p.Path + "?" + q.Encode()
}

func (p ListPagination) Items() []PaginationItem { return paginationItems(p.Page, p.Pages, p.PageURL) }

func (p ListPagination) PreviousURL() string {
	if p.Page > 1 {
		return p.PageURL(p.Page - 1)
	}
	return ""
}

func (p ListPagination) NextURL() string {
	if p.Page < p.Pages {
		return p.PageURL(p.Page + 1)
	}
	return ""
}
