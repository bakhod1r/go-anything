# Privacy

go-anything collects nothing and makes no network calls of its own. There is no telemetry and no
update check.

Recording runs your original code, and that code may do anything it normally does, including
network calls. Review what you record. `record`, `fuzz` and `bench` take `--sandbox auto|strict|off`
(default `auto`) and run the original under a sandbox:

- macOS: `sandbox-exec` with a generated profile. No network, and writes only to the temporary directory.
- Linux: `bwrap` (read-only root, no network, writes only to the temporary directory). `unshare` alone cuts
  the network but not the filesystem, so it does not count as a sandbox. Linux is untested.
- Neither present: only CPU limits apply. The run prints `NOT SANDBOXED` on stderr and writes the same
  line to the audit log (`record:sandbox`, `fuzz:sandbox`, `bench:sandbox`, with `pass` false).

`--sandbox strict` refuses to run when no sandbox exists. `--sandbox off` says so on stderr and in the
audit log. Reads are not restricted, so the original can still read your files; the sandbox stops
writes outside the temporary directory and any network use. Builds (`--build`, compilers) and
`--from-tests` commands are not sandboxed.

Recordings can contain data your code handled. The secret scan refuses recordings that contain
values of secret-looking environment variables or well-known credential shapes, but it is a safety
net, not a guarantee.
