package syncclient

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

// DeletionReviewError pauses reconciliation before any file or server mutation.
// A retry, restart or repeated empty response does not approve this plan.
type DeletionReviewError struct {
	Token         string
	Local, Remote []string
}

func (e *DeletionReviewError) Error() string {
	return fmt.Sprintf("синхронизация приостановлена: удаление локально %d, на сервере %d; проверьте файлы и корзину. Для подтверждения именно этого плана: -approve-deletions %s (один проход без -watch)", len(e.Local), len(e.Remote), e.Token)
}

func (s *syncer) reviewDeletions(local map[string]localEntry, remote map[string]remoteEntry, etag string) error {
	review := &DeletionReviewError{}
	localCount, remoteCount := 0, 0
	for p, l := range local {
		if l.Dir {
			continue
		}
		localCount++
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
	if !suspicious(len(review.Local), localCount) && !suspicious(len(review.Remote), remoteCount) {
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
