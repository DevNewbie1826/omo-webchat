# Multi-user omo container spike

Pinned runtime: `omo-ai@5.1.4` (`omo 5.1.4`, engine `senpi 2026.9.29-5`).
Image is built from the task-40 worktree Dockerfile; the spike Dockerfile is under `test/spike/`.

| Assumption | Status | Result |
| --- | --- | --- |
| a. account shell, allowlisted environment, and bash execution | VALIDATED | shell=true, allowlist=true, bash executable=true, Omo bash tool=true |
| b. group-readable skill discovery and /reload | VALIDATED | group skill=true, late skill appears only after reload=true, 0700 private skill hidden=true, reload response=true |
| c. HOME override and ~/.agents/skills resolution | VALIDATED | custom HOME skill discovered=true |
| d. traverse ACLs, brokered connect, peer credentials, and session reads | VALIDATED | brokered connect and SO_PEERCRED=true, traverse-only=true, omo-created session mode 0640 and webchat read=true, goal read=true |
| e. supplementary-group changes require process restart | VALIDATED | supplementary group list stayed unchanged=true |
| f. tini reaps killed engine processes without zombies | VALIDATED | PID1 tini=true, zombie count zero=true |
| g. default ACL preserves group-write for mode 0664 | VALIDATED | mode 0664=true, group write retained=true |

The attempt evidence file contains the exact command transcript for each check.
