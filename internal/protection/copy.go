// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/model"
)

func (c *Coordinator) copyExchange(ctx context.Context, peer fleet.Peer, q copyRequest, data io.Reader) (copyReply, error) {
	var reply copyReply
	input, e := frameCopy(q, data)
	if e != nil {
		return reply, e
	}
	var raw []byte
	if c.copyTransport != nil {
		raw, e = c.copyTransport(ctx, peer, input)
	} else {
		signer, err := fleet.CopySigner(c.StateDirectory(), false)
		if err != nil {
			return reply, errors.New("prepare and pair the backup copy key in Hosts & Connections")
		}
		raw, e = fleet.ExchangeCopy(ctx, peer, signer, input)
	}
	if e != nil {
		return reply, e
	}
	if e = decodeDocument(raw, &reply); e != nil {
		return reply, e
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	if !digest.MatchString(reply.Host) || reply.Host == q.From || reply.Storage == "" || reply.Directory == "" || (q.To != "" && q.To != reply.Host) || (q.Storage != "" && q.Storage != reply.Storage) {
		return reply, errors.New("destination host or storage differs from the review")
	}
	for _, name := range reply.Received {
		found := false
		for _, a := range q.Manifest.Artifacts {
			found = found || name == a.Name
		}
		if !found {
			return reply, errors.New("destination returned an unknown artifact")
		}
	}
	return reply, nil
}
func (c *Coordinator) copySource(ctx context.Context, ch model.Change) (*Repository, Set, string, error) {
	r, e := c.repository(c.BackupDirectory())
	if e != nil {
		return nil, Set{}, "", e
	}
	s, revision, e := r.reviewSet(ctx, ch.Target)
	if e != nil || s.Manifest == nil || !strings.EqualFold(s.Manifest.VMID, ch.VMID) || s.Manifest.Mode == "template" {
		r.Close()
		return nil, Set{}, "", errors.New("choose a completed backup belonging to this VM")
	}
	return r, s, revision, nil
}
func (c *Coordinator) reviewCopy(ctx context.Context, ch model.Change) (model.Plan, error) {
	var p model.Plan
	if ch.Kind != "backup.copy" || ch.Mode != "remote" || !vmID.MatchString(ch.VMID) || !setID.MatchString(ch.Target) || ch.Extra != "" || ch.Format != "" || !digest.MatchString(c.MoveHost) {
		return p, errors.New("invalid backup copy request")
	}
	peer, e := c.peer(ch.Value)
	if e != nil {
		return p, e
	}
	r, set, revision, e := c.copySource(ctx, ch)
	if e != nil {
		return p, e
	}
	defer r.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	reply, e := c.copyExchange(ctx, peer, copyRequest{Op: "probe", From: c.MoveHost, Manifest: *set.Manifest}, nil)
	if e != nil {
		return p, e
	}
	if !slices.Contains([]string{"absent", "incomplete", "completed"}, reply.State) {
		return p, errors.New("destination copy state is unsupported")
	}
	p = model.Plan{ID: model.ID(), Change: ch, Revision: model.Revision(revision, c.BackupDirectory(), peer.Endpoint(), peer.HostKey, reply.Host, reply.Storage), Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Copy this completed backup to the paired host. Verify every artifact before marking the remote copy complete. No VM is changed and no backup is deleted.", Resources: []string{scope(c.BackupDirectory(), ch.VMID), "remote-copy:" + reply.Host + ":" + ch.Target}, Before: map[string]string{"repository": c.BackupDirectory(), "sourceRevision": revision, "sourceHost": c.MoveHost, "manifest": manifestIdentity(*set.Manifest), "peerRevision": model.Revision(peer.Endpoint(), peer.HostKey), "destinationHost": reply.Host, "destinationStorage": reply.Storage, "destination": reply.Directory, "copyState": reply.State}}
	return p, nil
}
func (c *Coordinator) copyContext(ctx context.Context, p model.Plan) (fleet.Peer, *Repository, Set, error) {
	peer, e := c.peer(p.Change.Value)
	if e != nil {
		return peer, nil, Set{}, e
	}
	if c.MoveHost != p.Before["sourceHost"] || c.BackupDirectory() != p.Before["repository"] || model.Revision(peer.Endpoint(), peer.HostKey) != p.Before["peerRevision"] {
		return peer, nil, Set{}, errors.New("source or peer configuration changed")
	}
	r, s, revision, e := c.copySource(ctx, p.Change)
	if e != nil {
		return peer, nil, Set{}, e
	}
	if revision != p.Before["sourceRevision"] || manifestIdentity(*s.Manifest) != p.Before["manifest"] {
		r.Close()
		return peer, nil, Set{}, errors.New("source backup changed")
	}
	return peer, r, s, nil
}
func (c *Coordinator) runCopy(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	p := j.Plan
	peer, r, s, e := c.copyContext(ctx, p)
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	root, e := r.openSet(s.ID)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	q := copyRequest{Op: "begin", From: c.MoveHost, To: p.Before["destinationHost"], Storage: p.Before["destinationStorage"], Manifest: *s.Manifest}
	if e = cp("copy_begin"); e != nil {
		return "", "", e
	}
	reply, e := c.copyExchange(ctx, peer, q, nil)
	if e != nil {
		return "", "", e
	}
	for _, a := range s.Manifest.Artifacts {
		if slices.Contains(reply.Received, a.Name) {
			continue
		}
		if e = cp("copy_artifact_" + a.Name); e != nil {
			return "", "", e
		}
		if e = r.checkSet(s.ID, root); e != nil {
			return "", "", e
		}
		f, e := regular(root, a.Name, a.Bytes)
		if e != nil {
			return "", "", e
		}
		q.Op, q.Artifact = "put", a.Name
		_, e = c.copyExchange(ctx, peer, q, io.LimitReader(f, a.Bytes+1))
		f.Close()
		if e != nil {
			return "", "", e
		}
	}
	if e = cp("copy_verify_publish"); e != nil {
		return "", "", e
	}
	q.Op, q.Artifact = "finish", ""
	reply, e = c.copyExchange(ctx, peer, q, nil)
	if e != nil {
		return "", "", e
	}
	if reply.State != "verified" {
		return "", "", errors.New("remote copy was not verified")
	}
	if _, rev, e := r.reviewSet(ctx, s.ID); e != nil || rev != p.Before["sourceRevision"] {
		return "", "", errors.New("source metadata changed during transfer")
	}
	return "BACKUP_COPIED", "Remote backup copy was independently verified. The source backup and VM were retained.", nil
}
func (c *Coordinator) inspectCopy(ctx context.Context, j model.Job) (map[string]any, error) {
	p := j.Plan
	peer, r, s, e := c.copyContext(ctx, p)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	reply, e := c.copyExchange(ctx, peer, copyRequest{Op: "probe", From: c.MoveHost, To: p.Before["destinationHost"], Storage: p.Before["destinationStorage"], Manifest: *s.Manifest}, nil)
	if e != nil {
		return nil, e
	}
	b, _ := json.Marshal(reply)
	return map[string]any{"outcomes": map[string]string{"copy": reply.State}, "revision": model.Revision(p.Revision, string(b)), "canResolve": true, "copyState": reply.State, "receivedArtifacts": reply.Received, "message": "This inspection reads metadata only. Acknowledge this interrupted task, then review a new copy to resume remaining artifacts and verify the complete set."}, nil
}
