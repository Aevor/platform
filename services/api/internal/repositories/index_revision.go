package repositories

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/google/uuid"
)

func (s *Service) indexHead(id uuid.UUID) (string, error) {
	repo, err := git.PlainOpen(s.workspaces.Dir(id))
	if err != nil {
		return "", ErrWorkspaceNotReady
	}
	head, err := repo.Head()
	if err != nil {
		return "", ErrWorkspaceNotReady
	}
	return head.Hash().String(), nil
}

// Verify ancestry, bounded to 10,000 local commits. An ambiguous shallow or
// rewritten history fails closed rather than overwriting a newer snapshot.
func (s *Service) requireIndexDescendant(ctx context.Context, id uuid.UUID, previous, next string) error {
	if previous == next {
		return nil
	}
	repo, err := git.PlainOpen(s.workspaces.Dir(id))
	if err != nil {
		return ErrWorkspaceNotReady
	}
	target := plumbing.NewHash(previous)
	pending := []plumbing.Hash{plumbing.NewHash(next)}
	seen := make(map[plumbing.Hash]bool)
	for len(pending) > 0 && len(seen) < 10000 {
		if err := ctx.Err(); err != nil {
			return err
		}
		hash := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[hash] {
			continue
		}
		seen[hash] = true
		if hash == target {
			return nil
		}
		commit, err := repo.CommitObject(hash)
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("cannot verify index source ancestry")
		}
		pending = append(pending, commit.ParentHashes...)
	}
	return fmt.Errorf("index source ancestry could not be verified")
}
