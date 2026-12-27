#!/usr/bin/env bash
# Tests licence.sh with modules made here. It uses no network.

here=$(cd "$(dirname "$0")" && pwd)
script=$here/licence.sh
failed=0

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

ok() { echo "ok - $1"; }

bad() {
	echo "FAIL - $1"
	sed 's/^/    /' "$tmp/out" "$tmp/err"
	failed=1
}

mit() {
	cat <<'TEXT'
Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.
TEXT
}

# bsd CLAUSE3: CLAUSE3 is empty for the licence of two clauses.
bsd() {
	cat <<TEXT
Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.
2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.
$1

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
TEXT
}
third='3. Neither the name of Example Inc. nor the names of its contributors may be
   used to endorse or promote products derived from this software without
   specific prior written permission.'

# module makes an empty module folder, $dir.
count=0
module() {
	count=$((count + 1))
	dir=$tmp/module$count
	mkdir "$dir"
}

# run MODULE VERSION
run() {
	rm -rf "$tmp/text"
	bash "$script" "$1" "$2" "$dir" "$tmp/text/x.txt" >"$tmp/out" 2>"$tmp/err"
}

# known LICENCE WHAT
known() {
	if ! run example.org/m v1.0.0; then
		bad "$2: it failed"
	elif [ "$(cut -f 1 "$tmp/out")" != "$1" ]; then
		bad "$2: it does not say $1"
	elif ! cmp -s "$tmp/text/x.txt" "$dir/LICENSE"; then
		bad "$2: the text is not the module's"
	else
		ok "$2"
	fi
}

# refused MODULE VERSION WORDS WHAT expects a failure that names the module
# and holds WORDS, and no text.
refused() {
	if run "$1" "$2"; then
		bad "$4: it did not fail"
	elif ! grep -F "$1" "$tmp/err" | grep -qF -- "$3"; then
		bad "$4: it does not name $1 and say \"$3\""
	elif [ -e "$tmp/text/x.txt" ] || [ -s "$tmp/out" ]; then
		bad "$4: it left a result"
	else
		ok "$4"
	fi
}

module
{ printf 'The MIT License (MIT)\n\nCopyright (c) 2014 A. Person <a@example.org>\n\n'; mit; } >"$dir/LICENSE"
known MIT "MIT is known"

module
mit | sed 's/^The above copyright notice and this permission notice/& (including the next paragraph)/' >"$dir/LICENSE"
known MIT "MIT with its optional words is known"

module
{ echo 'Copyright (c) 2014 Example. All rights reserved.'; bsd "$third"; } >"$dir/LICENSE"
known BSD-3-Clause "BSD with three clauses is known"

module
{ echo 'Copyright (c) 2014 Example. All rights reserved.'; bsd ''; } >"$dir/LICENSE"
known BSD-2-Clause "BSD with two clauses is known"

module
{ echo 'Copyright (c) 2014 Example'; mit; echo 'The Software may not be sold.'; } >"$dir/LICENSE"
refused example.org/m v1.0.0 "not a licence text" "MIT with one more sentence is refused"

module
{ echo 'Copyright (c) 2014 Example, for non-commercial use only'; mit; } >"$dir/LICENSE"
refused example.org/m v1.0.0 "not a licence text" "a condition in the copyright line is refused"

module
bsd '3. This software may not be used in a submarine.' >"$dir/LICENSE"
refused example.org/m v1.0.0 "not a licence text" "BSD with another third clause is refused"

module
: >"$dir/LICENSE"
refused example.org/m v1.0.0 "not a licence text" "an empty licence file is refused"

module
mit >"$dir/LICENSE"
bsd "$third" >"$dir/LICENSE.other"
refused example.org/m v1.0.0 "more than one" "two licence files are refused"

module
mit >"$dir/LICENSE"
mkdir -p "$dir/sub/dir"
echo 'something else' >"$dir/sub/dir/COPYRIGHT"
refused example.org/m v1.0.0 sub/dir/COPYRIGHT "a licence file in a subfolder is refused and named"

for name in MIT-LICENSE.txt foo.LICENSE Third-Party-Notices.md; do
	module
	mit >"$dir/LICENSE"
	mkdir "$dir/sub"
	echo 'something else' >"$dir/sub/$name"
	refused example.org/m v1.0.0 "sub/$name" "sub/$name is refused and named"
done

module
mit >"$dir/LICENSE"
mkdir "$dir/testdata"
echo '{}' >"$dir/testdata/license.json"
known MIT "test data is not taken for a licence"

# The module that came without a licence file, and no other.
module
echo 'package ptb' >"$dir/ptb.go"
ptb=github.com/harenber/Pat-PTB
if ! run "$ptb" v0.0.1-beta1; then
	bad "Pat-PTB v0.0.1-beta1 has the text its author gave it: it failed"
elif [ "$(cut -f 1 "$tmp/out")" != MIT ] || ! cut -f 2 "$tmp/out" | grep -q 'without a licence file.*2026-12-13' ||
	! cut -f 3 "$tmp/out" | grep -q 86e72ff7aa7c10c186fd73142a42f55dd6efb1e8 ||
	! grep -q 'Torsten Harenberg' "$tmp/text/x.txt"; then
	bad "Pat-PTB v0.0.1-beta1 has the text its author gave it"
else
	ok "Pat-PTB v0.0.1-beta1 has the text its author gave it"
fi
refused "$ptb" v0.0.1-beta0 "no licence file" "another version of Pat-PTB without a licence file is refused"
refused example.org/m v0.0.1-beta1 "no licence file" "another module without a licence file is refused"

# The module with a notice of its own for one part, and no other. Go leaves a
# module's files read-only.
module
{ echo 'Copyright (c) 2014 Example'; mit; } >"$dir/LICENSE"
chmod a-w "$dir/LICENSE"
mkdir "$dir/lzhuf"
echo 'where lzhuf comes from' >"$dir/lzhuf/COPYRIGHT"
wl2k=github.com/la5nta/wl2k-go
if run "$wl2k" v1.0.2 && [ "$(cut -f 1 "$tmp/out")" = MIT ] && cut -f 2 "$tmp/out" | grep -q lzhuf &&
	grep -A 3 'lzhuf/COPYRIGHT' "$tmp/text/x.txt" | grep -q 'where lzhuf comes from' &&
	grep -q 'Permission is hereby granted' "$tmp/text/x.txt"; then
	ok "wl2k-go v1.0.2 has its licence and the notice of lzhuf"
else
	bad "wl2k-go v1.0.2 has its licence and the notice of lzhuf"
fi
refused "$wl2k" v1.0.3 lzhuf/COPYRIGHT "the notice of another version of wl2k-go is refused"
rm "$dir/lzhuf/COPYRIGHT"
refused "$wl2k" v1.0.2 lzhuf/COPYRIGHT "wl2k-go v1.0.2 without that notice is refused"

exit "$failed"
