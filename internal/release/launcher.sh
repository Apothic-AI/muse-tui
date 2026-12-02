#!/bin/sh
# muse-core launcher (swarm-m9aa).
#
# Runs the core that lives beside it, from any working directory, with no venv in a
# developer's home. lifecycle.md:261 says a bundled artifact may launch through a
# launcher and tells the caller not to rely on exec: the TUI kills a process GROUP,
# so a launcher that forks without exec would leave a python child behind. This
# script execs. Every path is derived from its own location, so the tree can be
# moved or copied whole.
#
# THE INTERPRETER IS THE SYSTEM python3, and the tree records which minor version it
# was built for. That is not laziness: pip installs wheels for the ABI of the python
# that runs it, and pydantic-core is compiled, so a tree built on 3.14 fails to
# import on 3.13 with an ImportError deep inside a shared object. A venv does not
# escape this either - its stdlib lives in the base installation, outside this tree -
# so the honest contract is: built for one python minor, checked here, and stated in
# a sentence a user can act on instead of a traceback they cannot.
set -eu
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
root=$(CDPATH= cd -- "$here/.." && pwd -P)
lib="$root/lib"
if [ ! -d "$lib/muse_core" ]; then
	echo "muse-core: this copy of Muse is incomplete (no core package at $lib). [reinstall]: reinstall Muse to restore it." >&2
	exit 78
fi
if ! command -v python3 >/dev/null 2>&1; then
	echo "muse-core: python3 is not installed, so the Muse core cannot start. [reinstall]: install python3 (3.10 or newer), then reinstall Muse." >&2
	exit 78
fi
want=$(cat "$root/python-version" 2>/dev/null || true)
have=$(python3 -c 'import sys; print("%d.%d" % sys.version_info[:2])' 2>/dev/null || true)
if [ -n "$want" ] && [ "$have" != "$want" ]; then
	echo "muse-core: this core was built for python $want and this machine has python ${have:-none}. [reinstall]: reinstall Muse, or install python $want." >&2
	exit 78
fi
PYTHONPATH="$lib"
export PYTHONPATH
PYTHONDONTWRITEBYTECODE=1
export PYTHONDONTWRITEBYTECODE
exec python3 -m muse_core "$@"
