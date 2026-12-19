package confluence

import (
	"bytes"
	"io"
	"strings"

	"golang.org/x/net/html"
)

// convertPageWithTasks converts a page body.view like convertPageHTML and
// keeps inline task states as GFM task markers.
func convertPageWithTasks(content string) (string, error) {
	content, restoreTasks := markTaskItems(content)
	markdown, err := convertPageHTML(content)
	if err != nil {
		return "", err
	}
	return restoreTasks(markdown), nil
}

// markTaskItems prefixes each item of a Confluence task list
// (<ul class="inline-task-list">, completed items carry class "checked") with
// a placeholder. The converter would otherwise drop the state, and literal
// "[x]" text would be escaped. The returned function turns the placeholders
// into GFM task markers.
func markTaskItems(content string) (string, func(string) string) {
	identity := func(markdown string) string { return markdown }
	if !strings.Contains(content, "inline-task-list") {
		return content, identity
	}
	done, todo := "WEKNORACONFLUENCETASKDONE", "WEKNORACONFLUENCETASKTODO"
	for strings.Contains(content, done) || strings.Contains(content, todo) {
		done, todo = done+"X", todo+"X"
	}

	var out strings.Builder
	var taskLists []bool // one entry per open <ul>/<ol>: is it a task list?
	pending := ""
	marked := false
	tokenizer := html.NewTokenizer(strings.NewReader(content))
	for {
		tokenType := tokenizer.Next()
		if tokenType == html.ErrorToken {
			if tokenizer.Err() != io.EOF {
				return content, identity
			}
			out.WriteString(pending)
			break
		}
		raw := tokenizer.Raw()
		isTag := tokenType == html.StartTagToken || tokenType == html.EndTagToken
		var token html.Token
		if pending == "" {
			out.Write(raw)
			if isTag {
				token = tokenizer.Token()
			}
		} else if tokenType == html.CommentToken || tokenType == html.TextToken && len(bytes.TrimSpace(raw)) == 0 {
			out.Write(raw)
			continue
		} else {
			original := string(raw)
			if isTag {
				token = tokenizer.Token()
			}
			// Keep a paragraph-wrapped task label on the marker's line.
			if tokenType == html.StartTagToken && token.Data == "p" {
				out.WriteString(original)
				out.WriteString(pending)
			} else {
				out.WriteString(pending)
				out.WriteString(original)
			}
			pending = ""
		}
		if !isTag {
			continue
		}
		switch token.Data {
		case "ul", "ol":
			if tokenType == html.StartTagToken {
				taskLists = append(taskLists, token.Data == "ul" && hasClass(token, "inline-task-list"))
			} else if len(taskLists) > 0 {
				taskLists = taskLists[:len(taskLists)-1]
			}
		case "li":
			if tokenType == html.StartTagToken && len(taskLists) > 0 && taskLists[len(taskLists)-1] {
				if hasClass(token, "checked") {
					pending = done + " "
				} else {
					pending = todo + " "
				}
				marked = true
			}
		}
	}
	if !marked {
		return content, identity
	}
	return out.String(), func(markdown string) string {
		return strings.NewReplacer(done, "[x]", todo, "[ ]").Replace(markdown)
	}
}

func hasClass(token html.Token, class string) bool {
	for _, attr := range token.Attr {
		if attr.Key == "class" {
			for _, name := range strings.Fields(attr.Val) {
				if name == class {
					return true
				}
			}
		}
	}
	return false
}
