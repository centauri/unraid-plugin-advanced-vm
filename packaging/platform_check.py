"""Embed the same host check used by avmd before the package download."""

import pathlib
import shlex
import xml.etree.ElementTree as ET


def add_platform_check(manifest):
    detector = pathlib.Path(__file__).resolve().parents[1] / "internal/host/platform.awk"
    step = ET.SubElement(manifest, "FILE", {"Run": "/bin/bash", "Method": "install"})
    ET.SubElement(step, "INLINE").text = "set -eu\nLC_ALL=C /usr/bin/awk -v mode=check " + shlex.quote(detector.read_text()) + "\n"
