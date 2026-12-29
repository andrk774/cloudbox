package syncclient

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
)

// DeletionReviewError pauses reconciliation before any file or server mutation.
// A retry, restart or repeated empty response does not approve this plan.
type DeletionReviewError struct {
	Token                        string
	Local, Remote                []string
	BlankUploads, RenamedUploads int
}

func (e *DeletionReviewError) Error() string {
	return fmt.Sprintf("Синхронизация приостановлена. К удалению локально %d, на сервере %d. Замен пустым файлом %d, массовых смен расширения %d. Проверьте документы и корзину. Для подтверждения этого плана запустите один проход без -watch с параметром -approve-deletions %s", len(e.Local), len(e.Remote), e.BlankUploads, e.RenamedUploads, e.Token)
}

// Count newly introduced suffixes only where an existing path of a different
// type disappeared. Handle both memo.txt -> memo.new and memo.txt -> memo.txt.new.
func (s *syncer) renamedBatch(local map[string]localEntry, missing []string) int {
	if len(missing) < 5 {
		return 0
	}
	known := map[string]bool{}
	for p, e := range s.st.Entries {
		if !e.Dir {
			known[strings.ToLower(path.Ext(p))] = true
		}
	}
	origins := map[string]string{}
	for _, p := range missing {
		ext := path.Ext(p)
		if ext != "" {
			origins[p] = strings.ToLower(ext)
			origins[strings.TrimSuffix(p, ext)] = strings.ToLower(ext)
		}
	}
	type batch struct {
		count int
		types map[string]bool
	}
	changes := map[string]*batch{}
	for p, e := range local {
		ext := path.Ext(p)
		key := strings.ToLower(ext)
		if _, exists := s.st.Entries[p]; exists || e.Dir || ext == "" || known[key] {
			continue
		}
		old, found := origins[strings.TrimSuffix(p, ext)]
		if !found {
			continue
		}
		if changes[key] == nil {
			changes[key] = &batch{types: map[string]bool{}}
		}
		changes[key].types[old] = true
		changes[key].count++
	}
	total := 0
	for _, batch := range changes {
		if batch.count >= 5 && len(batch.types) >= 2 {
			total += batch.count
		}
	}
	return total
}

func (s *syncer) reviewDeletions(local map[string]localEntry, remote map[string]remoteEntry, etag string) error {
	review := &DeletionReviewError{}
	localCount, remoteCount := 0, 0
	for p, l := range local {
		if l.Dir {
			continue
		}
		localCount++
		if old, ok := s.st.Entries[p]; ok && !old.Dir && old.Size > 0 && l.Size == 0 && l.SHA != old.SHA {
			if r, exists := remote[p]; exists && !r.IsDir && r.VersionID == old.Ver {
				review.BlankUploads++
			}
		}
		if prev, ok := s.st.Entries[p]; ok && !prev.Dir && prev.SHA == l.SHA {
			if _, exists := remote[p]; !exists {
				review.Local = append(review.Local, p)
			}
		}
	}
	for p, r := range remote {
		if r.IsDir {
			continue
		}
		remoteCount++
		if prev, ok := s.st.Entries[p]; ok && !prev.Dir && prev.Ver == r.VersionID {
			if _, exists := local[p]; !exists {
				review.Remote = append(review.Remote, p)
			}
		}
	}
	suspicious := func(n, total int) bool { return n > 0 && (n == total || n >= 100 || (n >= 5 && n*2 >= total)) }
	review.RenamedUploads = s.renamedBatch(local, review.Remote)
	if review.BlankUploads < 5 && review.RenamedUploads == 0 && !suspicious(len(review.Local), localCount) && !suspicious(len(review.Remote), remoteCount) {
		return nil
	}
	sort.Strings(review.Local)
	sort.Strings(review.Remote)
	// Bind approval to the account, root and complete current snapshots, not a
	// permanent setting that could silently approve a later, unrelated deletion.
	b, err := json.Marshal([]any{s.c.base, s.c.user, s.local, s.remote, etag, local, remote, s.st.Entries, review.Local, review.Remote})
	if err != nil {
		return err
	}
	hash := sha256.Sum256(b)
	review.Token = hex.EncodeToString(hash[:])
	if s.deleteApproval == review.Token {
		s.deleteApproval = ""
		return nil
	}
	return review
}
