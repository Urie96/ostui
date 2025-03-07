#!/usr/bin/zsh

go test .
revive
govulncheck
# golangci-lint run
markdownlint README.md

if type git-cliff > /dev/null ; then
    git-cliff > CHANGELOG.md
else
    printf "Need git-cliff to update CHANGELOG\n" 1>&2
fi

type csvtk >/dev/null || (
    printf "This script generate almost no useful reports without csvtk (https://github.com/shenwei356/csvtk)\n"
    exit 1
)

exec > METRICS.md

printf "# Software metrics\n"

if type go-licenses > /dev/null ; then
    printf "\n## Go build dependencies and licenses\n"
    printf "\n- %s\n\n" "$(grep -E '^go' go.mod)"
    go-licenses report . 2>/dev/null |\
        (printf "Package,License\n" ; csvtk -H cut -f 1,3) |\
        csvtk csv2md
    printf "\n"
else
    printf "Need go-licenses (https://github.com/google/go-licenses)\nto update licenses\n" 1>&2
fi

if type scc >/dev/null ; then
    printf "\n## LOC\n\n"
    scc -f csv . | csvtk csv2md
else
    printf "Need scc (https://github.com/boyter/scc)\nto update LOC metrics\n" 1>&2
fi

if type abcgo >/dev/null ; then
    printf "\n## ABC metrics\n\n"
    abcgo -sort -path . -no-test -format summary | sed 's/   */,/g' | csvtk csv2md
else
    printf "Need abcgo (https://github.com/droptheplot/abcgo)\nto update ABC metrics\n" 1>&2
fi

