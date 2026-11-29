package view

import (
	"regexp"
	"strings"
)

func DomainLabels(domains []string) string {
	labels := make([]string, len(domains))
	for i, d := range domains {
		labels[i] = "@" + d
	}
	return strings.Join(labels, " oder ")
}

type textPart struct{ Text, URL string }

type textBlock struct {
	Kind  string
	Lines [][]textPart
}

var publicURL = regexp.MustCompile(`https?://[^\s<>"']+`)

func rawPostText(source string) []textBlock {
	var blocks []textBlock
	for _, line := range strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			blocks = append(blocks, textBlock{})
			continue
		}
		kind := "paragraph"
		if strings.HasPrefix(line, "- ") {
			kind, line = "list", strings.TrimPrefix(line, "- ")
		}
		if strings.HasPrefix(line, "> ") {
			kind, line = "quote", strings.TrimPrefix(line, "> ")
		}
		if len(blocks) == 0 || blocks[len(blocks)-1].Kind != kind {
			blocks = append(blocks, textBlock{Kind: kind})
		}
		index := len(blocks) - 1
		blocks[index].Lines = append(blocks[index].Lines, postParts(line))
	}
	return blocks
}

func postParts(line string) []textPart {
	var parts []textPart
	for {
		match := publicURL.FindStringIndex(line)
		if match == nil {
			break
		}
		link := strings.TrimRight(line[match[0]:match[1]], ".,;:!?)]}")
		parts = append(parts, textPart{Text: line[:match[0]]}, textPart{Text: link, URL: link})
		line = line[match[0]+len(link):]
	}
	return append(parts, textPart{Text: line})
}
