# Meshtastic protobuf definitions

Copied unmodified from <https://github.com/meshtastic/protobufs>.

- **Version:** v2.8.4 (commit `5aea52024471beafe234564f123bc6dc961d0cd9`)
- **Licence:** GPL-3.0, see `LICENSE`
- **Contents:** `mesh.proto` and the files it imports. `admin.proto` is left out on purpose: the service only sends text and must not be able to configure a node.

The Go code in `internal/mesh/meshpb` is generated from these files with `make proto`. To update, replace the files with those from a newer tag, update the version above, and regenerate.
