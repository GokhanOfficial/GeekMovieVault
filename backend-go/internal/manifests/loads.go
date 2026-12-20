// loads.go records what the sidecar measured when it loaded a bundle.
//
// The columns this writes — sha256, size_bytes, hooks, loaded, load_error — have no
// producer in this process. A parse reads a manifest; it never downloads a bundle, so
// providerRows() deliberately leaves them zero. The sidecar downloads and requires
// every bundle on POST /registry/sync and answers with what it found, and this is the
// other end of that: after the first successful pass the panel has a digest for every
// loaded bundle, and the second push carries expected_sha256 for real.
//
// That is also the supply-chain gate. The sidecar refuses a download whose bytes do
// not match the expected digest; without a writer here, the value it compares against
// would be empty forever and the gate would accept whatever arrived next.
package manifests

import (
	"context"
	"fmt"
)

// ProviderLoad is one provider's outcome as the sidecar reported it.
//
// It is not a ProviderRow and deliberately not shaped like one. A ProviderRow is what
// a parse produced plus what a load measured; this is only the measurement, and it
// addresses the row it updates. Keeping the two apart is what stops a caller from
// handing an unmeasured field a zero value and having RecordLoads write it over a
// stored one.
type ProviderLoad struct {
	ManifestID string
	ProviderID string

	// Loaded is true for an entry from the answer's loaded[], false for one from
	// failed[].
	Loaded bool
	// Error is the answer's short wire string for a failed entry — one of the five
	// the contract pins. Empty for a loaded one.
	Error string

	// Hooks are the exports the loader actually found, not what the manifest claims.
	Hooks []string
	// SHA256 is the digest of the bytes the sidecar ran. This is the value the next
	// push sends as expected_sha256.
	SHA256 string
	// SizeBytes is not in the wire contract today. The sidecar's loader knows the
	// size, but its answer does not carry it, so this arrives as 0 and the column
	// stays as it was rather than being zeroed — see RecordLoads. Adding it is a
	// sidecar change, which this task does not make.
	SizeBytes int64

	// Name, Categories and Formats are the loader's echo of the manifest. They are
	// applied only when non-empty: the manifest is still the authority, and a loader
	// that reported nothing must not blank a row the parse filled.
	Name       string
	Categories []string
	Formats    []string
}

// RecordLoads writes the sidecar's load report onto the provider rows.
//
// One UPDATE per entry, all inside one transaction. Never an INSERT and never a
// DELETE: a provider the sidecar did not mention is a provider that did not load, and
// its row already says so after a parse. Inserting would invent a row no manifest
// declares; deleting would remove a provider the next parse would put back, and would
// make a partially-failing sidecar look like a shrinking pool.
//
// An UPDATE that matches no row is SKIPPED, not an error. It happens normally: the
// manifest was re-synced between the push and this write and no longer declares that
// provider, so the row is legitimately gone. Failing the batch for it would mean one
// racing edit discarded the measurement of every other provider in the answer.
//
// SizeBytes is not in the wire contract today, so it arrives as 0. The column is
// written only when the report carries a positive value, which leaves it at 0 for a
// provider that has never been measured — the honest state — rather than making a
// future sidecar's zero read as "this bundle is empty". Inventing a number here from
// len(body) somewhere else would be a different number that looks the same.
func (s *Store) RecordLoads(ctx context.Context, loads []ProviderLoad) error {
	if len(loads) == 0 {
		return nil
	}

	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("manifests: record loads: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, load := range loads {
		n, ok := parseID(load.ManifestID)
		if !ok {
			// A manifest id that is not a number cannot address a row. Same treatment as
			// a row that is gone: the report named something this table cannot hold.
			continue
		}

		if load.Loaded {
			// size_bytes is written only when the report carries one: Task 3's answer does
			// not include it, so today it always arrives as 0 and the column keeps whatever
			// it had. The guard is here rather than in the caller because a zero from a
			// future sidecar that did send the field would otherwise read as "this bundle is
			// empty" and overwrite a real measurement.
			if _, err := tx.ExecContext(ctx,
				`UPDATE manifest_providers
				    SET sha256 = ?, hooks = ?, loaded = 1, load_error = '',
				        size_bytes = CASE WHEN ? > 0 THEN ? ELSE size_bytes END
				  WHERE manifest_id = ? AND provider_id = ?`,
				load.SHA256, encodeStringList(nonNil(load.Hooks)),
				load.SizeBytes, load.SizeBytes,
				n, load.ProviderID); err != nil {
				return fmt.Errorf("manifests: record load of %s-%s: %w", load.ManifestID, load.ProviderID, err)
			}

			// The echo columns, in a second statement so the first one stays the measurement
			// and this one stays the description. Only non-empty values are applied: the
			// manifest is the authority, and a loader that reported nothing must not blank a
			// row the parse filled. The CASE guards do that in SQL rather than in a read-modify
			// -write, so two concurrent writers cannot lose each other's fields.
			if load.Name != "" || len(load.Categories) > 0 || len(load.Formats) > 0 {
				if _, err := tx.ExecContext(ctx,
					`UPDATE manifest_providers
					    SET name = CASE WHEN ? <> '' THEN ? ELSE name END,
					        categories = CASE WHEN ? <> '[]' THEN ? ELSE categories END,
					        formats = CASE WHEN ? <> '[]' THEN ? ELSE formats END
					  WHERE manifest_id = ? AND provider_id = ?`,
					load.Name, load.Name,
					encodeStringList(nonNil(load.Categories)), encodeStringList(nonNil(load.Categories)),
					encodeStringList(nonNil(load.Formats)), encodeStringList(nonNil(load.Formats)),
					n, load.ProviderID); err != nil {
					return fmt.Errorf("manifests: record load of %s-%s: echo: %w", load.ManifestID, load.ProviderID, err)
				}
			}
			continue
		}

		// A failed load says nothing about the digest: the sidecar may have refused a
		// download on a hash mismatch, in which case the stored digest is the one that
		// matters and blanking it would re-arm the gate. Only the two columns that
		// describe the failure are touched.
		if _, err := tx.ExecContext(ctx,
			`UPDATE manifest_providers
			    SET loaded = 0, load_error = ?
			  WHERE manifest_id = ? AND provider_id = ?`,
			load.Error, n, load.ProviderID); err != nil {
			return fmt.Errorf("manifests: record load of %s-%s: %w", load.ManifestID, load.ProviderID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("manifests: record loads: commit: %w", err)
	}
	return nil
}
