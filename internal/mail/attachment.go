package mail

import (
	"bytes"
	"context"

	"github.com/andrk774/cloudbox/internal/antivirus"
)

// Attachment fetches and scans decoded attachment bytes before they can be
// downloaded or copied. The caller must authorize the mailbox first.
func (s *Service) Attachment(ctx context.Context, a *Account, folder string, uid uint32, n int) (*Attachment, []byte, error) {
	raw, err := s.Raw(ctx, a, folder, uid)
	if err != nil {
		return nil, nil, err
	}
	att, data, err := AttachmentData(raw, n)
	if err != nil {
		return nil, nil, err
	}
	if err := antivirus.Scan(ctx, bytes.NewReader(data), int64(len(data))); err != nil {
		return nil, nil, err
	}
	return att, data, nil
}
