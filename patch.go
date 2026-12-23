package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type Operation struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

var errLost = errors.New("update does not fit the board")

func applyAll(board map[string]any, operations []Operation) error {
	for _, operation := range operations {
		if err := applyOne(board, operation); err != nil {
			return fmt.Errorf("%s %s: %w", operation.Op, operation.Path, err)
		}
	}
	return nil
}

func applyOne(board map[string]any, operation Operation) error {
	path := strings.TrimPrefix(operation.Path, "/")
	var root any = board
	if strings.HasPrefix(path, "s:") {
		uid, rest, found := strings.Cut(path, "/")
		event := findEvent(board, uid)
		if event == nil || !found {
			return errLost
		}
		root, path = event, rest
	}
	if path == "" {
		return errLost
	}
	keys := strings.Split(path, "/")
	for i, key := range keys {
		keys[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(key)
	}
	_, err := change(root, keys, operation)
	return err
}

func findEvent(board map[string]any, uid string) map[string]any {
	at := strings.LastIndex(uid, "e:")
	if at < 0 {
		return nil
	}
	id, _, _ := strings.Cut(uid[at+2:], "~")
	events, _ := board["events"].([]any)
	for _, entry := range events {
		if event, ok := entry.(map[string]any); ok && event["id"] == id {
			return event
		}
	}
	return nil
}

func change(node any, keys []string, operation Operation) (any, error) {
	key, last := keys[0], len(keys) == 1
	switch node := node.(type) {
	case map[string]any:
		if !last {
			child, found := node[key]
			if !found {
				return nil, errLost
			}
			changed, err := change(child, keys[1:], operation)
			if err == nil {
				node[key] = changed
			}
			return node, err
		}
		switch operation.Op {
		case "add", "replace":
			node[key] = operation.Value
		case "remove":
			delete(node, key)
		default:
			return nil, errLost
		}
		return node, nil
	case []any:
		index, err := strconv.Atoi(key)
		if key == "-" {
			index, err = len(node), nil
		}
		if err != nil || index < 0 || index > len(node) {
			return nil, errLost
		}
		if last && operation.Op == "add" {
			return slices.Insert(node, index, operation.Value), nil
		}
		if index == len(node) {
			return nil, errLost
		}
		if !last {
			changed, err := change(node[index], keys[1:], operation)
			if err == nil {
				node[index] = changed
			}
			return node, err
		}
		switch operation.Op {
		case "replace":
			node[index] = operation.Value
			return node, nil
		case "remove":
			return slices.Delete(node, index, index+1), nil
		}
	}
	return nil, errLost
}
