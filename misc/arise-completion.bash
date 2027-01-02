# arise(1) bash completion — sources this file to enable tab completion
#
# Source in ~/.bashrc or drop in /usr/share/bash-completion/completions/

_arise() {
    local cur prev words cword
    _init_completion -n = || return

    local commands="sync index install uninstall unmerge remove select deselect recover rescue query state search installed info inspect profile history audit perl-cleaner python-cleaner maintain bugs bug-report dispatch-conf quickpkg clean depclean prune env-update ldconfig config news preserved-rebuild revdep-rebuild bench doctor plan-diff why simulate solve explore draft tui use alternatives overlays commands libraries sets slots"
    local package_sets="@world @system @profile @selected @selected-packages @selected-sets @installed @live-rebuild @module-rebuild @preserved-rebuild @x11-module-rebuild @golang-rebuild @rust-rebuild @changed-subslot @changed-deps @downgrade @unavailable"

    local audit_sub="world binary python perl cleanup dependencies plan"
    local doctor_sub="health network graphics session rescue portage linkage storage vdb deps llvm package-use package-policy world all"
    local news_sub="list read display plan"

    if [[ $prev == --graph ]]; then
        COMPREPLY=($(compgen -W "dot mermaid" -- "$cur"))
        return
    fi

    if [[ $prev == --progress ]]; then
        COMPREPLY=($(compgen -W "auto plain off" -- "$cur"))
        return
    fi

    if [[ $cword -eq 1 ]]; then
        if [[ $cur == -* ]]; then
            _arise_flags
        else
            COMPREPLY=($(compgen -W "$commands" -- "$cur"))
        fi
        return
    fi

    local cmd="${words[1]}"

    if [[ $cword -eq 2 && $cur == --t* ]]; then
        case "$cmd" in
            rescue|python-cleaner|perl-cleaner|use|alternatives|sets|slots|overlays|commands|libraries|news|dispatch-conf|search|recover|doctor|profile|depclean|clean)
                COMPREPLY=($(compgen -W "--tui" -- "$cur"))
                return ;;
        esac
    fi

    case "$cmd" in
        clean)
            if [[ $cword -eq 2 ]]; then
                COMPREPLY=($(compgen -W "distfiles binpkgs builds failed-builds journals cache git all" -- "$cur"))
            elif [[ ${words[2]} == git ]]; then
                COMPREPLY=($(compgen -W "--pretend --apply --json --help" -- "$cur"))
            elif [[ $prev == --older-than ]]; then
                COMPREPLY=($(compgen -W "24h 7d 2w" -- "$cur"))
            elif [[ ${words[2]} == journals ]]; then
                COMPREPLY=($(compgen -W "--older-than --keep --pretend --apply --json --help" -- "$cur"))
            elif [[ ${words[2]} == failed-builds ]]; then
                COMPREPLY=($(compgen -W "--older-than --pretend --apply --json --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "--older-than --keep --pretend --apply --deep --json --help" -- "$cur"))
            fi
            ;;
        config)
            if [[ $cword -eq 2 ]]; then
                if [[ $cur == -* ]]; then
                    _arise_flags
                else
                    _arise_pkg_atoms "$cur"
                    if [[ show == "$cur"* ]]; then
                        COMPREPLY+=(show)
                    fi
                fi
            elif [[ ${words[2]} == show && ( $cword -eq 3 || ( $cword -eq 4 && $prev == --json ) ) ]]; then
                if [[ $cur == -* ]]; then
                    COMPREPLY=($(compgen -W "--json --help" -- "$cur"))
                else
                    COMPREPLY=($(compgen -W "history.format history.incomplete.format history.stats.format search.format install.show-estimates install.smart-jobs dispatch-conf.editor dispatch-conf.merge-tool output.color output.progress resolver.strictness rescue.effort recovery.keep clean.keep clean.older-than" -- "$cur"))
                fi
            fi
            ;;
        install|uninstall|unmerge|remove|select|deselect|quickpkg)
            if [[ $cur == -* ]]; then
                _arise_flags
            else
                _arise_pkg_atoms "$cur"
            fi
            ;;
        state)
            COMPREPLY=($(compgen -W "json fixture installed installed-cpv available available-cpv" -- "$cur"))
            ;;
        query)
            if [[ $prev == --ebuild && $cur == -* ]]; then
                COMPREPLY=($(compgen -W "--local --include-masked" -- "$cur"))
            elif [[ $cur == -* ]]; then
                COMPREPLY=($(compgen -W "--versions --ebuild --best-visible --all-best-visible --metadata= --expand-virtual --type=ebuild --type=binary --type=installed" -- "$cur"))
            else
                _arise_pkg_atoms "$cur"
            fi
            ;;
        installed)
            if [[ $cur == -* ]]; then
                COMPREPLY=($(compgen -W "--versions --cpv --match --has --best --contents --owner --uses --size --check --null" -- "$cur"))
            else
                _arise_pkg_atoms "$cur"
            fi
            ;;
        inspect)
            if [[ $cur == -* ]]; then
                COMPREPLY=($(compgen -W "--json --strict --locked --target-kernel=" -- "$cur"))
            else
                _arise_pkg_atoms "$cur"
            fi
            ;;
        history)
            if [[ $prev == --log ]]; then
                _filedir
            elif [[ $prev == --format ]]; then
                if [[ ${words[2]} == stats ]]; then
                    COMPREPLY=($(compgen -W "default" -- "$cur"))
                else
                    COMPREPLY=($(compgen -W "compact default" -- "$cur"))
                fi
            elif [[ $prev == --kind ]]; then
                COMPREPLY=($(compgen -W "all merge unmerge sync" -- "$cur"))
            elif [[ $cword -eq 2 && $cur != -* ]]; then
                COMPREPLY=($(compgen -W "list current insights stats incomplete transactions changes" -- "$cur"))
            elif [[ ${words[2]} == insights ]]; then
                COMPREPLY=($(compgen -W "--tui --since --log --transaction-log --limit --binhost --binaries --inspect --download-mbps --json --help" -- "$cur"))
            elif [[ ${words[2]} == --tui ]]; then
                if [[ $prev == --within ]]; then
                    COMPREPLY=($(compgen -W "5m 15m 30m 1h" -- "$cur"))
                else
                    COMPREPLY=($(compgen -W "--within --log --help" -- "$cur"))
                fi
            elif [[ ${words[2]} == current || ${words[2]} == -c ]]; then
                if [[ $prev == --within ]]; then
                    COMPREPLY=($(compgen -W "5m 15m 30m 1h" -- "$cur"))
                else
                    COMPREPLY=($(compgen -W "--tui --details --within --log --json --help" -- "$cur"))
                fi
            elif [[ ${words[2]} == changes ]]; then
                COMPREPLY=($(compgen -W "--json --help" -- "$cur"))
            elif [[ ${words[2]} == transactions && $cur == -* ]]; then
                COMPREPLY=($(compgen -W "--log --since --until --limit --utc --json --help" -- "$cur"))
            elif [[ $cur == -* ]]; then
                local history_options="--log --since --until --kind --limit --utc --format --json --help"
                if [[ $cword -eq 2 ]]; then
                    history_options="--tui $history_options"
                fi
                COMPREPLY=($(compgen -W "$history_options" -- "$cur"))
            else
                _arise_pkg_atoms "$cur"
            fi
            ;;
        profile)
            if [[ $cword -eq 2 ]]; then
                COMPREPLY=($(compgen -W "show list diff why plan --help" -- "$cur"))
            elif [[ ${words[2]} == plan || ${words[2]} == why ]]; then
                COMPREPLY=($(compgen -W "--json --help" -- "$cur"))
            elif [[ ${words[2]} == list ]]; then
                COMPREPLY=($(compgen -W "--all --json --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "--explain --json --help" -- "$cur"))
            fi
            ;;
        audit)
            if [[ $cword -eq 2 ]]; then
                COMPREPLY=($(compgen -W "$audit_sub" -- "$cur"))
            elif [[ ${words[2]} == world ]]; then
                case "$prev" in
                    --sort) COMPREPLY=($(compgen -W "time indirect deps size compile rebuild review" -- "$cur")) ;;
                    --log|--transaction-log) _filedir ;;
                    --binhost) COMPREPLY=($(compgen -W "configured" -- "$cur")) ;;
                    *) COMPREPLY=($(compgen -W "--sort --limit --exclude --since --log --transaction-log --binaries --binhost --json --verbose --help" -- "$cur")) ;;
                esac
            elif [[ ${words[2]} == plan ]]; then
                case "$prev" in
                    --binhost) COMPREPLY=($(compgen -W "configured" -- "$cur")) ;;
                    *) COMPREPLY=($(compgen -W "--tui --binaries --binhost --since --log --transaction-log --inspect --download-mbps --json --help $package_sets" -- "$cur")) ;;
                esac
            elif [[ ${words[2]} == binary ]]; then
                case "$prev" in
                    --binhost) COMPREPLY=($(compgen -W "configured" -- "$cur")) ;;
                    *) COMPREPLY=($(compgen -W "--tui --binaries --binhost --inspect --json --help" -- "$cur")) ;;
                esac
            fi
            ;;
        perl-cleaner)
            COMPREPLY=($(compgen -W "--modules --allmodules --libperl --all --reallyall --resume --pretend --dont-delete-leftovers --skipfirst" -- "$cur"))
            ;;
        python-cleaner)
            COMPREPLY=($(compgen -W "--check --pretend --fix --resume --probe --remove-unavailable" -- "$cur"))
            ;;
        maintain)
            if [[ $cword -eq 2 ]]; then
                COMPREPLY=($(compgen -W "world moveinst merges resume vdb" -- "$cur"))
            elif [[ ${words[2]} == vdb ]]; then
                if [[ $prev == --from-vdb || $prev == --from-repo ]]; then
                    _filedir -d
                else
                    COMPREPLY=($(compgen -W "--check --fix --from-vdb --from-repo --restore-iuse" -- "$cur"))
                fi
            elif [[ $cword -eq 3 && ${words[2]} == merges ]]; then
                COMPREPLY=($(compgen -W "--check --fix --purge" -- "$cur"))
            elif [[ $cword -eq 3 ]]; then
                COMPREPLY=($(compgen -W "--check --fix" -- "$cur"))
            fi
            ;;
        news)
            if [[ $cword -eq 2 ]]; then
                COMPREPLY=($(compgen -W "$news_sub" -- "$cur"))
            elif [[ $prev == --export ]]; then
                _filedir
            elif [[ ${words[2]} == plan ]]; then
                COMPREPLY=($(compgen -W "--item --since --export --json --help" -- "$cur"))
            elif [[ $cword -eq 3 && ${words[2]} == read ]]; then
                COMPREPLY=($(compgen -W "all" -- "$cur"))
            fi
            ;;
        rescue)
            if [[ $prev == --effort ]]; then
                COMPREPLY=($(compgen -W "auto quick normal deep exhaustive" -- "$cur"))
            elif [[ $cword -eq 2 && $cur == -* ]]; then
                COMPREPLY=($(compgen -W "--effort" -- "$cur"))
            elif [[ $cword -eq 2 ]]; then
                COMPREPLY=($(compgen -W "plan apply cycles bootstrap-plan history verify bootstrap launchers tools cache work" -- "$cur"))
            elif [[ $cword -eq 3 ]]; then
                case "${words[2]}" in
                    plan) COMPREPLY=($(compgen -W "--binary --effort @world" -- "$cur")) ;;
                    apply) COMPREPLY=($(compgen -W "--effort" -- "$cur")) ;;
                    history) COMPREPLY=($(compgen -W "--fetch --commits --timeout --effort --help" -- "$cur")) ;;
                    bootstrap-plan) COMPREPLY=($(compgen -W "@world --tui" -- "$cur")) ;;
                    bootstrap) COMPREPLY=($(compgen -W "--create --python" -- "$cur")) ;;
                    launchers|tools) COMPREPLY=($(compgen -W "--from-root --fix" -- "$cur")) ;;
                    cache) COMPREPLY=($(compgen -W "--fetch" -- "$cur")) ;;
                    work) COMPREPLY=($(compgen -W "--clean" -- "$cur")) ;;
                esac
            fi
            ;;
        doctor)
            if [[ $cword -eq 2 ]]; then
                COMPREPLY=($(compgen -W "$doctor_sub --json" -- "$cur"))
            elif [[ $cword -eq 3 && ${words[2]} == deps ]]; then
                COMPREPLY=($(compgen -W "--suggest --without" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "--json" -- "$cur"))
            fi
            ;;
        why)
            COMPREPLY=($(compgen -W "--installed --keep --trace --suggest --tui" -- "$cur"))
            ;;
        simulate)
            COMPREPLY=($(compgen -W "--remove --enable-use --disable-use $package_sets" -- "$cur"))
            ;;
        commands|libraries)
            if [[ $prev == --package ]]; then
                _arise_pkg_atoms "$cur"
            else
                COMPREPLY=($(compgen -W "--package --verbose --json --tui --help" -- "$cur"))
            fi
            ;;
        bugs)
            if [[ $prev == --limit || $prev == --search || $prev == --comments ]]; then
                return 0
            elif [[ $cur == -* || -z $cur ]]; then
                local bug_options="--all --limit --search --comments --help"
                if [[ ${words[2]} != --tui ]]; then
                    bug_options+=" --json"
                    if [[ $cword -eq 2 ]]; then
                        bug_options+=" --tui"
                    fi
                fi
                COMPREPLY=($(compgen -W "$bug_options" -- "$cur"))
            elif [[ $cur != [0-9]* ]]; then
                _arise_pkg_atoms "$cur"
            fi
            ;;
        sets)
            COMPREPLY=($(compgen -W "--verbose --json --tui --help $package_sets" -- "$cur"))
            ;;
        slots)
            COMPREPLY=($(compgen -W "--retire --verbose --json --tui --help" -- "$cur"))
            ;;
        overlays)
            if [[ $prev == --set ]]; then
                COMPREPLY=($(compgen -W "$package_sets" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "--without --set --fetch --verbose --json --tui --help" -- "$cur"))
            fi
            ;;
        alternatives)
            COMPREPLY=($(compgen -W "--verbose --json --tui --help" -- "$cur"))
            ;;
        use)
            COMPREPLY=($(compgen -W "--flag --verbose --json --tui --help" -- "$cur"))
            ;;
        draft)
            COMPREPLY=($(compgen -W "list show save preview compare --tui --fixes --without --remove --use $package_sets" -- "$cur"))
            ;;
        explore)
            COMPREPLY=($(compgen -W "--use --cost --fixes --keywords --keyword --graph --json --plain $package_sets" -- "$cur"))
            ;;
        solve)
            COMPREPLY=($(compgen -W "--tui --avoid --keep-use --minimize-build-time --keep --no-removals --no-downgrades --minimize-rebuilds --prefer-binary $package_sets" -- "$cur"))
            ;;
        plan-diff)
            COMPREPLY=($(compgen -W "--json" -- "$cur"))
            ;;
        search)
            if [[ $cur == -* ]]; then
                _arise_flags
            else
                _arise_pkg_atoms "$cur"
            fi
            ;;
        info)
            COMPREPLY=($(compgen -W "--value --repositories --repo-path --repository-config --masters --eclasses --eclass-path --license-path --use-desc --preserved-libs --is-protected --filter-protected --colors" -- "$cur"))
            ;;
        dispatch-conf)
            if [[ $prev == --editor || $prev == --merge-tool ]]; then
                COMPREPLY=($(compgen -c -- "$cur"))
            elif [[ $cword -eq 2 && $cur == -* ]]; then
                COMPREPLY=($(compgen -W "--history --restore --editor --merge-tool --help" -- "$cur"))
            elif [[ $cur == -* && ( ${words[2]} == --editor* || ${words[2]} == --merge-tool* ) ]]; then
                COMPREPLY=($(compgen -W "--editor --merge-tool" -- "$cur"))
            elif [[ $cword -eq 4 && ${words[2]} == --restore ]]; then
                COMPREPLY=($(compgen -W "0 1 2 3 4 5 6 7 8 9" -- "$cur"))
            else
                _filedir
            fi
            ;;
        depclean)
            COMPREPLY=($(compgen -W "--pretend --keep --since-last-update --after-deselect --graph" -- "$cur"))
            ;;
        sync|index|state|bug-report|prune|env-update|ldconfig|preserved-rebuild|revdep-rebuild|bench)
            _arise_flags
            ;;
        recover)
            case "$prev" in
                prune-sets) COMPREPLY=($(compgen -W "configured" -- "$cur")) ;;
                inspect-set|plan-rollback|restore-set|undo-cleanup|verify-set) _filedir -d ;;
                *) COMPREPLY=($(compgen -W "status rollback --all-active inspect-set plan-rollback restore-set undo-cleanup verify-set pin-set unpin-set prune-sets" -- "$cur")) ;;
            esac
            ;;
    esac
    return 0
}

_arise_flags() {
    local flags=(
        -1 -O -o -e -N -D -p -a -q -v -t -b -B -k -K -f -n -g -G -j -l
        --oneshot --nodeps --onlydeps --emptytree --newuse --deep --pretend
        --ask --quiet --verbose --tree --buildpkg --buildpkgonly --usepkg
        --usepkgonly --fetchonly --noreplace --getbinpkg --getbinpkgonly
        --jobs --load-average
        --ask --autounmask-write --backtrack --binpkg-respect-use --buildpkg
        --buildpkgonly --changed-deps --changed-use --check-bugs --color --progress --compact
        --complete-graph --graph --db --deep --desc --deselect --exact
        --fetchonly --getbinpkg --getbinpkgonly
        --ignore-built-slot-operator-deps --jobs --keep-going --load-average
        --name-only --newuse --nodeps --noreplace --oneshot --onlydeps --pretend
        --quiet --regex --reinstall --repo --repo-url --resolver-timeout --resume
        --approve-plan --approve-plan-sha256
        --save-plan --preflight-only --plan-dir --journal-dir --resume-file
        --work-dir --jobs-tmpdir-require-free-gb --fetch-jobs --smart-jobs --compiler-jobs --jobs-memory-mib --jobs-cpus --show-estimates --strictness
        --search-and --search-brief --search-care --search-category
        --search-count-only --search-depends-on --search-dump --search-duplicates
        --search-format --search-has-use --search-has-version --search-installed
        --search-json --search-keywords --search-license --search-masked
        --search-maintainer --search-orphaned
        --search-name --search-not --search-only-names --search-overflow --search-repo-only
        --search-print --search-required-by --search-slot --search-sort
        --search-stable --search-system --search-testing --search-use
        --search-versions --search-world --skipfirst --tree
        --unordered-display --usepkg --usepkgonly --verbose --with-bdeps
    )
    COMPREPLY=($(compgen -W "${flags[*]}" -- "$cur"))
}

_arise_pkg_atoms() {
    local cur="$1"
    local db="/var/lib/arise/data"
    local repo="/var/db/repos/gentoo"

    if [[ -x ./arise ]]; then
        local arise_cmd=./arise
    elif command -v arise &>/dev/null; then
        local arise_cmd=arise
    else
        _arise_pkg_from_fs "$cur"
        return
    fi

    if [[ -f $db/MANIFEST ]]; then
        local pkgs
        pkgs=$($arise_cmd search --name-only --format '<category>/<name>' --search-name "$cur" 2>/dev/null | head -200)
        if [[ -n $pkgs ]]; then
            local IFS=$'\n'
            COMPREPLY=($(compgen -W "$pkgs" -- "$cur"))
        fi
    else
        _arise_pkg_from_fs "$cur"
    fi
}

_arise_pkg_from_fs() {
    local cur="$1"
    local repo="/var/db/repos/gentoo"
    local prefix="${cur%%/*}"
    local rest="${cur#*/}"

    if [[ $cur == */* ]]; then
        local dir="$repo/$prefix"
        if [[ -d $dir ]]; then
            local pkgs
            pkgs=$(ls -1 "$dir" 2>/dev/null)
            if [[ -n $pkgs ]]; then
                local IFS=$'\n'
                COMPREPLY=($(compgen -P "$prefix/" -W "$pkgs" -- "$rest"))
            fi
        fi
    else
        local categories
        if [[ -d $repo ]]; then
            categories=$(ls -1d "$repo"/*/ 2>/dev/null | xargs -n1 basename 2>/dev/null)
        fi
        if [[ -n $categories ]]; then
            local IFS=$'\n'
            COMPREPLY=($(compgen -W "$categories" -- "$cur"))
        fi
    fi
}

complete -F _arise arise
