#!/usr/bin/env bash

try_description() {
  printf 'Sample package %s published by make try; this is version %s.' "$1" "$2"
}

try_changelog() {
  local version="$1" prefix="" major minor patch p shown=0
  if [[ "$version" == v* ]]; then
    prefix=v
    version="${version#v}"
  fi
  IFS=. read -r major minor patch <<<"$version"
  for ((p = patch; p >= 0; p--)); do
    if [ "$shown" -eq 8 ]; then
      printf -- '- Older versions: see the version list in the portal.\n'
      break
    fi
    if [ "$p" -eq 0 ]; then
      printf -- '- **%s%s.%s.0**: first version, published by make try.\n' "$prefix" "$major" "$minor"
    else
      printf -- '- **%s%s.%s.%s**: patch %s, published by the make try upgrade step.\n' "$prefix" "$major" "$minor" "$p" "$p"
    fi
    shown=$((shown + 1))
  done
}

try_readme() {
  local file="$1" name="$2" version="$3" lang="$4" install="$5"
  cat >"$file" <<EOF
# $name

$(try_description "$name" "$version")

![version $version](https://img.shields.io/badge/make%20try-$version-blue)

## Install

\`\`\`$lang
$install
\`\`\`

## What the portal should show

| Check | Expected |
| --- | --- |
| README | this page, rendered from the package |
| Version | $version |
| Metadata | license MIT and the description, homepage, source repository and dependencies the format declares |

- Tables, lists, code blocks and https images are kept.
- A relative link such as [the contributing guide](docs/CONTRIBUTING.md) points into the source repository, or loses its link when there is none.
- [x] Task lists turn into check marks.
- [ ] Unchecked items too.

<span onclick="alert('make try')">The sanitizer removes the onclick attribute from this text.</span>

<script>alert('make try')</script>

## Changelog

$(try_changelog "$version")
EOF
}
