# SPDX-License-Identifier: GPL-2.0-only
# Shared by the native installer and the diagnostic binary. Read OS metadata as
# data, without sourcing it.
function read_fields(path, fields,    line, eq, key, val, q, n) {
    while ((n = (getline line < path)) > 0) {
        eq = index(line, "=")
        if (!eq) continue
        key = substr(line, 1, eq - 1)
        val = substr(line, eq + 1)
        sub(/[[:space:]]+$/, "", val)
        q = substr(val, 1, 1)
        if ((q == "\"" || q == "'") && substr(val, length(val)) == q)
            val = substr(val, 2, length(val) - 2)
        fields[key] = val
    }
    close(path)
    return n == 0
}
function valid_version(v) {
    return v ~ /^[0-9]+[.][0-9]+([.][0-9]+)?([-+][a-zA-Z0-9][a-zA-Z0-9.+-]*)?$/
}
BEGIN {
    read_fields(root "/etc/unraid-version", marker)
    if (!read_fields(root "/etc/os-release", release))
        read_fields(root "/usr/lib/os-release", release)

    id = tolower(release["ID"])
    like = " " tolower(release["ID_LIKE"]) " "
    split(like, parents)
    for (i in parents) family[parents[i]] = 1
    unraid_id = (id == "unraid-os" || id == "unraid")
    fedora = (id == "fedora" || id == "ucore" || family["fedora"] || tolower(release["IMAGE_ID"]) == "ucore")
    base = fedora ? "fedora" : ((id == "slackware" || family["slackware"]) ? "slackware" : (id ? "other" : "unknown"))
    # Older GNU awk can abort when an absent array field is passed to a function.
    declared_version = release["VERSION_ID"] ""
    v = marker["version"]
    marked = valid_version(v)
    if (!marked) v = unraid_id && valid_version(declared_version) ? declared_version : ""
    split(v, parts, /[.]/)
    split(declared_version, declared, /[.]/)
    mismatch = unraid_id && valid_version(declared_version) && declared[1]+0 != parts[1]+0

    supported = 0
    if (fedora)
        reason = "Fedora-based host detected. This beta requires the Unraid 7 plugin system."
    else if (parts[1]+0 >= 8)
        reason = "This Unraid release requires a separately validated plugin integration."
    else if (mismatch || !marked || parts[1]+0 != 7 || parts[2]+0 < 2 || (id && !unraid_id && id != "slackware"))
        reason = "This beta requires Unraid 7.2 or later in the 7.x series."
    else {
        supported = 1
        reason = ""
    }
    if (mode == "check") {
        if (!supported) print reason
        exit !supported
    }
    if (id !~ /^[a-z0-9._-]+$/) id = ""
    printf "{\"unraid\":\"%s\",\"distribution\":\"%s\",\"base\":\"%s\",\"serviceSupported\":%s,\"reason\":\"%s\"}\n", v, id, base, supported ? "true" : "false", reason
}
