# What the scripts must agree on about the source archives of a release.
# They read this file with "jq -L FOLDER 'include "source-archive"; ...'".

# Whether a licence asks for the source to be handed out with the program:
# any version of the GPL or the LGPL, also as one of several licences.
def asks_for_source: test("GPL");

# The names of the parts inside this component whose licence asks for the
# source. $all are the sources of the list, where "inside" holds the ids of
# programs, or the components of a manifest, where it is one id.
def parts_with_source($all):
	.id as $id
	| [$all[]
		| select(.licence | asks_for_source)
		| select([.inside // empty] | flatten | index($id))
		| .name // .id];

# Whether the release holds a source archive of this component. It does when
# its own licence asks for that, and when that of a part linked into it does:
# the LGPL wants a person to be able to change the part and link the program
# with it again, and that takes the source of the program too.
def needs_source_archive($all): (.licence | asks_for_source) or (parts_with_source($all) | length > 0);

# The name of the source archive. $source is the address that the manifest has
# for the component: that of an archive, or of the tree of a commit. A source
# inside several programs has one archive; its IDs are SOURCE-in-PROGRAM.
def source_archive($id; $version; $source):
	($id | sub("-in-.*"; "")) as $name
	| if ($source | test("/tree/[0-9a-f]{40}$")) then
		"\($name)-\($source[-40:][:10])-source.tar.gz"
	elif ($source | test("\\.tar\\.[a-z0-9]+$")) then
		"\($name)-\($version)-source.tar.\($source | sub(".*\\.tar\\."; ""))"
	else
		error("\($id) needs a source archive, and \($source) is neither a tar archive nor a commit")
	end;
