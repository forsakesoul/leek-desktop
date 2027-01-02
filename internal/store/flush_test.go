package store

import (
	"os"
	"reflect"
	"testing"
)

// The syncer's tests take the wait away. The app must have it.
func TestAWriteIsFlushedByDefault(t *testing.T) {
	if reflect.ValueOf(syncFile).Pointer() != reflect.ValueOf((*os.File).Sync).Pointer() {
		t.Error("a write does not wait on the disk")
	}
}
