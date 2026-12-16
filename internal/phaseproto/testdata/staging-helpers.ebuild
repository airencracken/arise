S=${WORKDIR}

src_install() {
	check_status() {
		local want=$1
		shift
		nonfatal "$@"
		local got=$?
		[[ $got == "$want" ]] || die "$*: status $got, expected $want"
	}
	check_entry() {
		local want=$1 name=$2 path="${ED%/}/${2#/}" got=absent
		if [[ -L $path ]]; then
			got="symlink $(readlink "$path")"
		elif [[ -e $path ]]; then
			got=$(stat -c '%F %a' "$path") || die
		fi
		[[ $got == "$want" ]] || die "$name: $got, expected $want"
	}
	umask 022
	mkdir -p tree/sub
	printf 'input\n' > tree/sub/data
	printf 'manual\n' > sample.1
	cp sample.1 sample.ja.1
	cp sample.1 sample.n
	gzip -nc sample.1 > packed.1.gz
	printf 'html\n' > index.html
	chmod 0750 tree/sub/data
	chmod 0700 tree/sub
	printf hidden > tree/.hidden
	ln -s sub/data tree/nested-link
	ln -s tree/sub/data linked
	ln -s missing dangling
	insinto /data
	insopts -m0640
	diropts -m0711
	check_status 0 doins -r tree
	check_entry 'regular file 640' /data/tree/sub/data
	check_entry 'directory 711' /data/tree/sub
	check_entry 'regular file 640' /data/tree/.hidden
	check_entry 'symlink sub/data' /data/tree/nested-link
	check_status 0 doins linked
	check_entry 'symlink tree/sub/data' /data/linked
	check_status 0 doins dangling
	check_entry 'symlink missing' /data/dangling
	check_status 0 newins linked renamed-link
	check_entry 'symlink tree/sub/data' /data/renamed-link
	# PMS 12.3.9 extends doins link preservation to newins, including dangling links.
	check_status 0 newins dangling renamed-dangling
	check_entry "symlink missing" /data/renamed-dangling
	check_status 0 newins - generated <<< 'newins stdin control'
	check_entry 'regular file 640' /data/generated
	check_status 0 fperms -R 0750 /data/tree
	check_status 0 fperms -x /data/generated
	check_status 0 fperms -- 0640 /data/generated
	check_status 0 fperms -Rc 0700 /data/tree
	check_status 0 fperms 0600 data/generated
	check_status 0 fowners "$(id -u):$(id -g)" data/generated
	check_status 0 fowners -v "$(id -u):$(id -g)" /data/generated
	mkdir -p "$T/mock-sysroot/etc"
	printf 'audit-fixture-user:x:%s:%s::/:/bin/sh\n' "$(id -u)" "$(id -g)" > "$T/mock-sysroot/etc/passwd"
	printf 'audit-fixture-group:x:%s:\n' "$(id -g)" > "$T/mock-sysroot/etc/group"
	SYSROOT="$T/mock-sysroot" ESYSROOT="$T/mock-sysroot" check_status 0 fowners audit-fixture-user:audit-fixture-group /data/generated
	check_status 0 insinto usr/local/share/probe
	check_status 0 exeinto usr/local/libexec/probe
	check_status 0 dodir usr/local/example
	check_entry 'directory 711' /usr/local/example
	diropts -m0755
	insopts -m0644
	exeopts -m0700
	diropts -m0700
	check_status 0 doinitd sample.1
	check_entry 'directory 755' /etc/init.d
	diropts -m0755
	local init_mode=755
	[[ $EAPI != 7 ]] || init_mode=700
	check_entry "regular file $init_mode" /etc/init.d/sample.1
	check_status 0 dobin sample.1
	check_entry 'regular file 755' /usr/bin/sample.1
	check_status 0 newsbin sample.1 renamed
	check_entry 'regular file 755' /usr/sbin/renamed
	exeinto /execs
	check_status 0 doexe sample.1
	check_entry 'regular file 700' /execs/sample.1
	check_status 0 newman sample.1 plain.5
	check_status 0 newman - stdin.1 <<< '.so man1/sample.1'
	check_entry 'regular file 644' /usr/share/man/man1/stdin.1
	check_status 0 newman sample.1 renamed.fr.1
	check_entry 'regular file 644' /usr/share/man/fr/man1/renamed.1
	check_status 0 doman sample.ja.1
	check_entry 'regular file 644' /usr/share/man/ja/man1/sample.1
	check_entry absent /usr/share/man/man1/sample.ja.1
	check_status 0 doman -i18n=nl sample.1
	check_entry 'regular file 644' /usr/share/man/nl/man1/sample.1
	check_status 0 doman sample.n
	check_entry 'regular file 644' /usr/share/man/mann/sample.n
	check_status 0 doman packed.1.gz
	cmp packed.1.gz "$ED/usr/share/man/man1/packed.1.gz" || die 'compressed manual changed'
	check_status 1 doman
	dodir /links
	check_status 0 dosym source /links/symlink
	check_entry 'symlink source' /links/symlink
	if [[ $EAPI != 7 ]]; then
		check_status 0 dosym -r /usr/lib /usr/lib/self
		check_entry 'symlink .' /usr/lib/self
	fi
	check_status 0 dodoc tree/sub/data
	check_entry 'regular file 644' /usr/share/doc/${PF}/data
	HTML_DOCS=(index.html)
	DOCS=()
	check_status 0 einstalldocs
	check_entry 'regular file 644' /usr/share/doc/${PF}/html/index.html
	HTML_DOCS=()
	DOCS=(tree)
	check_status 0 einstalldocs
	check_entry 'regular file 644' /usr/share/doc/${PF}/tree/sub/data
	docinto custom
	DOCS=(index.html)
	check_status 0 einstalldocs
	check_entry 'regular file 644' /usr/share/doc/${PF}/index.html
	check_entry absent /usr/share/doc/${PF}/custom/index.html
	check_status 0 insopts
	check_status 0 exeopts
	check_status 0 diropts
	check_status 0 doins sample.1
	check_entry 'regular file 755' /usr/local/share/probe/sample.1
	check_status 0 keepdir /kept
	check_entry "regular empty file 644" "/kept/.keep_${CATEGORY}_${PN}-${SLOT%/*}"
}
