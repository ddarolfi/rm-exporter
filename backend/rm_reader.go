package backend

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

type DocId = string
type DocInfo struct {
	// Required
	Id       DocId
	ParentId DocId
	IsFolder bool
	Name     string

	// Optional
	Bookmarked   bool
	LastModified *time.Time
	FileType     *string
	DisplayPath  *string
	TabletPath   []string
}

func parseDocsResponse(bytes []byte) ([]DocInfo, error) {
	data := []map[string]interface{}{}
	err := json.Unmarshal(bytes, &data)

	if err != nil {
		return nil, err
	}

	result := []DocInfo{}
	for _, item := range data {
		info := DocInfo{}

		// Required elements
		info.Id = item["ID"].(string)
		info.ParentId = item["Parent"].(string)
		info.IsFolder = bool(item["Type"].(string) == "CollectionType")
		info.Name = item["VissibleName"].(string)

		// Optional elements
		if _, ok := item["ModifiedClient"]; ok {
			last, err := time.Parse("2006-01-02T15:04:05.000Z", item["ModifiedClient"].(string))
			if err == nil {
				info.LastModified = &last
			}
		}

		if t, ok := item["fileType"].(string); ok {
			info.FileType = &t
		}

		info.Bookmarked = item["Bookmarked"].(bool)

		result = append(result, info)
	}

	return result, nil
}

func readDocs(tablet *Tablet) ([]DocInfo, error) {
	if tablet == nil {
		return nil, fmt.Errorf("readDocs error: not connected to the tablet")
	}

	directories := []string{""}
	result := []DocInfo{}
	client := tablet.HTTP(30 * time.Second)

	for len(directories) > 0 {
		id := directories[0]
		directories = directories[1:]

		url := tablet.BaseURL() + "/documents/" + id

		req, err := http.NewRequest(http.MethodPost, url, &bytes.Buffer{})
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Connection", "keep-alive")
		req.Header.Set("User-Agent", userAgent)

		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}

		respBytes, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("tablet returned HTTP code %d for /documents/%s", resp.StatusCode, id)
		}

		elements, err := parseDocsResponse(respBytes)
		if err != nil {
			return nil, err
		}

		for _, element := range elements {
			if element.IsFolder {
				directories = append(directories, element.Id)
			}
		}

		result = append(result, elements...)
	}

	return result, nil
}

type RmReader struct {
	/* For an collection with DocId 'id', map[id] stores elements in that folder.
	   For a root element the 'id' is empty
	*/
	children map[DocId][]DocInfo

	docById map[DocId]DocInfo
}

/*
Reads all the items the rM tablet and stores them.
Past items are cleared in case read() was called previously.
*/
func (r *RmReader) Read(tablet *Tablet) error {
	r.children = make(map[DocId][]DocInfo)
	r.docById = make(map[DocId]DocInfo)

	docs, err := readDocs(tablet)
	if err != nil {
		return err
	}

	for _, doc := range docs {
		r.children[doc.ParentId] = append(r.children[doc.ParentId], doc)
	}

	for _, doc := range docs {
		r.docById[doc.Id] = doc
	}

	return nil
}

func (r *RmReader) GetFolder(id DocId) []DocInfo {
	if items, ok := r.children[id]; ok {
		return items
	}
	return []DocInfo{}
}

func (r *RmReader) GetCheckedFiles(selection *FileSelection) []DocInfo {
	ids := selection.GetCheckedItems()
	files := r.getElementsByIds(ids)
	r.fillPaths(files)

	slices.SortFunc(files, func(i, j DocInfo) int {
		c := strings.Compare(*i.DisplayPath, *j.DisplayPath)
		if c != 0 {
			return c
		}
		return strings.Compare(i.Id, j.Id)
	})
	return files
}

func (r *RmReader) getElementsByIds(ids []DocId) []DocInfo {
	result := []DocInfo{}
	for _, id := range ids {
		result = append(result, r.docById[id])
	}
	return result
}

func (r *RmReader) GetChildrenMap() map[DocId][]DocInfo {
	return r.children
}

func (r *RmReader) fillPaths(items []DocInfo) {
	for i, item := range items {
		p := r.getDisplayPath(item)
		items[i].DisplayPath = &p
		items[i].TabletPath = r.getTabletPath(item)
	}
}

func (r *RmReader) getTabletPath(item DocInfo) []string {
	id := item.Id

	l := []string{}
	for id != "" {
		item := r.docById[id]
		l = append(l, item.Name)
		id = item.ParentId
	}
	slices.Reverse(l)

	return l
}

func (r *RmReader) getDisplayPath(item DocInfo) string {
	tabletPath := r.getTabletPath(item)
	for i, x := range tabletPath {
		if strings.Contains(x, "/") {
			tabletPath[i] = "'" + x + "'"
		}
	}

	return strings.Join(tabletPath, "/")
}
