"""Writing a stage's outputs so that a reader never sees half of them.

A stage killed while it writes, or one that fails half way, must not leave
a file that looks finished: each file is written beside its destination
and renamed over it (os.replace is atomic on one file system, on Windows
too), and a directory is built beside its destination and swapped in.
"""
import json
import os
import pathlib
import shutil

import numpy as np


def _tmp(path):
    path = pathlib.Path(path)
    return path.with_name(f'.{path.name}.{os.getpid()}.tmp')


def write_bytes(path, data):
    path = pathlib.Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = _tmp(path)
    with open(tmp, 'wb') as fh:
        fh.write(data)
        fh.flush()
        os.fsync(fh.fileno())
    os.replace(tmp, path)


def write_text(path, text):
    """UTF-8 on every platform (Windows defaults to the ANSI code page)."""
    write_bytes(path, text.encode('utf-8'))


def write_json(path, obj, **kw):
    write_text(path, json.dumps(obj, ensure_ascii=False, **kw))


def save_npz(path, compressed=False, **arrays):
    path = pathlib.Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = _tmp(path)
    with open(tmp, 'wb') as fh:          # a file object: np.savez would add .npz to a name
        (np.savez_compressed if compressed else np.savez)(fh, **arrays)
        fh.flush()
        os.fsync(fh.fileno())
    os.replace(tmp, path)


def copy_file(src, dest):
    write_bytes(dest, pathlib.Path(src).read_bytes())


def staging(dest):
    """An empty directory beside dest to build its new contents in."""
    dest = pathlib.Path(dest)
    tmp = dest.with_name(f'.{dest.name}.new')
    if tmp.exists():
        shutil.rmtree(tmp)
    tmp.mkdir(parents=True)
    return tmp


def swap_in(tmp, dest):
    """Replace the directory dest by tmp: the old one is moved aside first
    (a directory cannot be renamed over another on Windows), so a reader
    sees the old contents or the new, and briefly none, never a mix."""
    tmp, dest = pathlib.Path(tmp), pathlib.Path(dest)
    old = dest.with_name(f'.{dest.name}.old')
    if old.exists():
        shutil.rmtree(old)
    if dest.exists():
        os.replace(dest, old)
    os.replace(tmp, dest)
    if old.exists():
        shutil.rmtree(old, ignore_errors=True)
