"""Historical SQL test vectors only; standalone service owns a separate migration registry."""

import sqlite3
from contextlib import contextmanager
from pathlib import Path

root = Path(__file__).with_name("fixtures") / "website-migrations"
original = (root / "original.sql").read_text()
upgrade = (root / "upgrade.sql").read_text()
document_tree = (root / "document_tree.sql").read_text()


@contextmanager
def connect_database(path):
    connection = sqlite3.connect(path, timeout=5)
    try:
        connection.execute("PRAGMA foreign_keys=ON")
        yield connection
    finally:
        connection.close()
