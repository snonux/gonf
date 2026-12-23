package file

import (
	"git.buetow.org/gonf/internal/atomicfile"
	"git.buetow.org/gonf/plan"
	opt "git.buetow.org/gonf/resource/options"
)

// Batch applies many files as one unit, the way resource/dir copies a source
// tree. Every file is applied exactly as by Ensure; the batch only shares
// what is the same for all of them: the owner and group lookups, the locally
// detected template facts, and the fsync of each parent directory, which
// Close runs once per directory instead of once per file.
//
// A Batch is not safe for concurrent use and must not outlive the apply it
// was made for, because its cached ids are never refreshed.
type Batch struct {
	planFacts *templateFacts
	detected  *templateFacts
	owners    map[ownerKey]atomicfile.Owner
	dirs      atomicfile.Dirs
}

// ownerKey is one configured user and group pair.
type ownerKey struct{ user, group string }

// NewBatch returns an empty batch. facts, when not nil, are the plan apply's
// destination facts every template renders from (see ensureWithFacts);
// nil means the locally detected ones.
func NewBatch(facts *plan.Facts) *Batch {
	b := &Batch{owners: map[ownerKey]atomicfile.Owner{}}
	if facts != nil {
		tf := templateFacts(*facts)
		b.planFacts = &tf
	}
	return b
}

// Ensure is the package's Ensure as part of the batch.
func (b *Batch) Ensure(path string, opts ...opt.FileOption) error {
	f, err := build(path, opts...)
	if err != nil {
		return err
	}
	f.batch = b
	f.templateFacts = b.planFacts
	return f.apply()
}

// Close makes the batch's renames durable. Call it also after a failed
// Ensure, for the files applied before it.
func (b *Batch) Close() { b.dirs.Sync() }

// ownerIDs is resolveIDs with the batch's cache; failures are not cached.
func (b *Batch) ownerIDs(user, group string) (uid, gid int, err error) {
	key := ownerKey{user: user, group: group}
	if owner, ok := b.owners[key]; ok {
		return owner.UID, owner.GID, nil
	}
	if uid, gid, err = resolveIDs(user, "", group); err != nil {
		return -1, -1, err
	}
	b.owners[key] = atomicfile.Owner{UID: uid, GID: gid}
	return uid, gid, nil
}

// localFacts is localTemplateFacts, detected once per batch.
func (b *Batch) localFacts() templateFacts {
	if b.detected == nil {
		facts := localTemplateFacts()
		b.detected = &facts
	}
	return *b.detected
}
