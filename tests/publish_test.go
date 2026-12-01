package tests

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/publish"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/rpm"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// An upload asks for its dist, the publisher builds and signs it, the repository serves the index with its key,
// and a dist emptied of packages loses its index.
func TestPublishAPT(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	pub := publish.New(rt)

	p := newProject(t, st, "pub")
	tok := member(t, st, a, p, permission.All)

	code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "stable", "visibility": "public"})
	if code != http.StatusCreated || out["repo"].(map[string]any)["signing_key"] != "default" {
		t.Fatalf("create: %d %v", code, out)
	}

	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	if code, body := send(t, srv, "POST", "/api/v1/repos/stable/packages?dist=bookworm", bytes.NewReader(fixture(t, "hello.deb")), auth); code != http.StatusCreated {
		t.Fatalf("upload: %d %s", code, body)
	}

	if n, err := pub.Once(t.Context()); err != nil || n != 1 {
		t.Fatalf("publish: %d %v", n, err)
	}

	root := "/r/" + p.Name + "/stable/"
	base := root + "apt/"
	_, key := send(t, srv, "GET", root+"key.asc", nil, nil)
	ring, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(key))
	if err != nil {
		t.Fatalf("key.asc: %v\n%s", err, key)
	}

	code, inRelease := send(t, srv, "GET", base+"dists/bookworm/InRelease", nil, nil)
	block, _ := clearsign.Decode(inRelease)
	if code != http.StatusOK || block == nil {
		t.Fatalf("InRelease: %d %s", code, inRelease)
	}

	if _, err := block.VerifySignature(ring, nil); err != nil {
		t.Fatalf("InRelease does not verify with key.asc: %v", err)
	}

	if !strings.Contains(string(block.Plaintext), "main/binary-amd64/Packages") {
		t.Errorf("Release:\n%s", block.Plaintext)
	}

	_, release := send(t, srv, "GET", base+"dists/bookworm/Release", nil, nil)
	_, sig := send(t, srv, "GET", base+"dists/bookworm/Release.gpg", nil, nil)
	armored := string(key)
	signer, err := pgp.ParsePublic(armored)
	if err != nil {
		t.Fatal(err)
	}

	if err := signer.Verify(release, sig); err != nil {
		t.Errorf("Release.gpg: %v", err)
	}

	code, packages := send(t, srv, "GET", base+"dists/bookworm/main/binary-amd64/Packages", nil, nil)
	if code != http.StatusOK || !strings.Contains(string(packages), "Filename: pool/main/h/hello-pkgyard/") {
		t.Errorf("Packages: %d\n%s", code, packages)
	}

	if code, bin := send(t, srv, "GET", root+"key.gpg", nil, nil); code != http.StatusOK || bytes.HasPrefix(bin, []byte("-----")) {
		t.Errorf("key.gpg: %d", code)
	}

	// Nothing waits once it is built.
	if code, out := a.call("GET", "/api/v1/repos/stable", tok, p.ID, nil); code != http.StatusOK || len(out["pending"].([]any)) != 0 {
		t.Errorf("pending after publish: %v", out["pending"])
	}

	// The key a repository signs with is not deleted.
	if code, _ := a.raw("DELETE", "/api/v1/keys/default", tok, p.ID, nil); code != http.StatusConflict {
		t.Errorf("delete a key in use: %d", code)
	}

	// The last package gone, the dist has no index.
	_, out = a.call("GET", "/api/v1/repos/stable/packages", tok, p.ID, nil)
	id := out["packages"].([]any)[0].(map[string]any)["id"].(string)
	if code, _ := a.raw("DELETE", "/api/v1/repos/stable/packages/"+id, tok, p.ID, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}

	if n, err := pub.Once(t.Context()); err != nil || n != 1 {
		t.Fatalf("publish after delete: %d %v", n, err)
	}

	if code, _ := send(t, srv, "GET", base+"dists/bookworm/InRelease", nil, nil); code != http.StatusNotFound {
		t.Errorf("an emptied dist still has an index: %d", code)
	}
}

// A key is made in the project or imported, its secret never answered, an unprotected one only.
func TestSigningKeys(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "keys")
	tok := member(t, st, a, p, permission.All)
	reader := member(t, st, a, p, "keys:read")

	k, err := pgp.Generate("Imported", "ops@example.com", pgp.Ed25519)
	must(t, err)
	private, _ := k.PrivateArmored()
	code, body := a.raw("POST", "/api/v1/keys", tok, p.ID, map[string]any{"name": "imported", "private_key": private})
	if code != http.StatusCreated || !strings.Contains(string(body), k.Fingerprint()) || strings.Contains(string(body), "PRIVATE") {
		t.Fatalf("import: %d %s", code, body)
	}

	if code, _ := a.raw("POST", "/api/v1/keys", tok, p.ID, map[string]any{"name": "imported"}); code != http.StatusConflict {
		t.Errorf("a second key of a name: %d", code)
	}

	if code, _ := a.raw("POST", "/api/v1/keys", reader, p.ID, map[string]any{"name": "nope"}); code != http.StatusForbidden {
		t.Errorf("a reader made a key: %d", code)
	}

	pub, _ := k.PublicArmored()
	if code, _ := a.raw("POST", "/api/v1/keys", tok, p.ID, map[string]any{"name": "pub", "private_key": pub}); code != http.StatusBadRequest {
		t.Errorf("a public key imported: %d", code)
	}

	code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "signed", "signing_key": "imported"})
	if code != http.StatusCreated || out["repo"].(map[string]any)["signing_key"] != "imported" {
		t.Fatalf("a repository with a named key: %d %v", code, out)
	}

	if code, out := a.call("GET", "/api/v1/keys", reader, p.ID, nil); code != http.StatusOK || len(out["keys"].([]any)) != 1 {
		t.Errorf("list: %d %v", code, out)
	}
}

// A dist asked for again while a publisher builds it stays asked for, and a claimed request is no other
// publisher's until its lease ends.
func TestPublishRequestsSurviveARebuild(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	a := projectClient{t: t, srv: server.New(rt)}
	p := newProject(t, st, "race")
	tok := member(t, st, a, p, permission.All)
	_, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "r"})
	repoID := out["repo"].(map[string]any)["id"].(string)

	ctx := t.Context()
	first := time.Now().UTC().Add(-time.Minute)
	must(t, st.Publish.Request(ctx, repoID, "apt", "bookworm", first))

	claims, err := st.Publish.Claim(ctx, time.Now().UTC(), time.Minute, 10)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %v %v", claims, err)
	}

	if again, _ := st.Publish.Claim(ctx, time.Now().UTC(), time.Minute, 10); len(again) != 0 {
		t.Fatalf("claimed twice: %v", again)
	}

	must(t, st.Publish.Request(ctx, repoID, "apt", "bookworm", time.Now().UTC()))
	must(t, st.Publish.Done(ctx, claims[0]))
	if pending, _ := st.Publish.Pending(ctx, repoID); len(pending) != 1 {
		t.Fatalf("a request made during the build was dropped: %v", pending)
	}

	claims, _ = st.Publish.Claim(ctx, time.Now().UTC(), time.Minute, 10)
	must(t, st.Publish.Done(ctx, claims[0]))
	if pending, _ := st.Publish.Pending(ctx, repoID); len(pending) != 0 {
		t.Fatalf("a built request stayed: %v", pending)
	}
}

// An rpm release gets signed repodata per architecture, and a noarch package is served from the architecture's
// directory its repodata points into.
func TestPublishRPM(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "rpm")
	tok := member(t, st, a, p, permission.All)

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "tools", "visibility": "public"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	for _, f := range []string{"hello.rpm", "hello-doc.rpm"} {
		if code, body := send(t, srv, "POST", "/api/v1/repos/tools/packages?dist=el9", bytes.NewReader(fixture(t, f)), auth); code != http.StatusCreated {
			t.Fatalf("upload %s: %d %s", f, code, body)
		}
	}

	if n, err := publish.New(rt).Once(t.Context()); err != nil || n != 1 {
		t.Fatalf("publish: %d %v", n, err)
	}

	root := "/r/" + p.Name + "/tools/"
	base := root + "rpm/"
	_, key := send(t, srv, "GET", root+"key.asc", nil, nil)
	verifier, err := pgp.ParsePublic(string(key))
	must(t, err)

	code, repomd := send(t, srv, "GET", base+"el9/x86_64/repodata/repomd.xml", nil, nil)
	_, sig := send(t, srv, "GET", base+"el9/x86_64/repodata/repomd.xml.asc", nil, nil)
	if code != http.StatusOK || verifier.Verify(repomd, sig) != nil {
		t.Fatalf("repomd.xml: %d, signature %v", code, verifier.Verify(repomd, sig))
	}

	doc := base + "el9/x86_64/Packages/h/hello-pkgyard-doc-1.2.3~rc1-2.noarch.rpm"
	code, body := send(t, srv, "GET", doc, nil, nil)
	if m, err := (rpm.Format{}).Parse(bytes.NewReader(body)); code != http.StatusOK || err != nil || m.Name != "hello-pkgyard-doc" {
		t.Errorf("noarch from x86_64: %d %v", code, err)
	}
}

// A repository signs an uploaded rpm with its key unless told otherwise.
func TestRPMUploadsAreSigned(t *testing.T) {
	db, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "sign")
	tok := member(t, st, a, p, permission.All)
	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}

	code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "signed", "visibility": "public"})
	if code != http.StatusCreated || out["repo"].(map[string]any)["sign_packages"] != "all" {
		t.Fatalf("create: %d %v", code, out)
	}

	orig := fixture(t, "hello.rpm")
	code, body := send(t, srv, "POST", "/api/v1/repos/signed/packages?dist=el9", bytes.NewReader(orig), auth)
	if code != http.StatusCreated {
		t.Fatalf("upload: %d %s", code, body)
	}

	_, file := send(t, srv, "GET", "/r/"+p.Name+"/signed/rpm/el9/x86_64/Packages/h/hello-pkgyard-1.2.3~rc1-2.x86_64.rpm", nil, nil)
	m, err := rpm.Format{}.Parse(bytes.NewReader(file))
	if err != nil || m.Fields[pkgformat.FieldSigned] != true || bytes.Equal(file, orig) {
		t.Fatalf("served file is not signed: %v", err)
	}

	_, key := send(t, srv, "GET", "/r/"+p.Name+"/signed/key.asc", nil, nil)
	verifier, _ := pgp.ParsePublic(string(key))
	sig := rpmHeaderSignature(t, file)
	start, end := m.Fields["header_start"].(int64), m.Fields["header_end"].(int64)
	if err := verifier.Verify(file[start:end], sig); err != nil {
		t.Errorf("the package is not signed with the repository's key: %v", err)
	}

	if !strings.Contains(string(body), `"sha256":"`+sha256Hex(file)+`"`) {
		t.Errorf("the upload answers another digest than the stored file's: %s", body)
	}

	// The same file sent again is the package held, though signing it again, a second on, makes other bytes.
	time.Sleep(1100 * time.Millisecond)
	if code, body := send(t, srv, "POST", "/api/v1/repos/signed/packages?dist=el9", bytes.NewReader(orig), auth); code != http.StatusConflict ||
		!strings.Contains(string(body), `"code":"exists"`) {
		t.Errorf("the same rpm again: %d %s", code, body)
	}

	// A row stored before content hashes were kept has its own worked out of its file the first time.
	_, err = db.ExecContext(t.Context(), `UPDATE packages SET content_hash = ''`)
	must(t, err)
	if code, body := send(t, srv, "POST", "/api/v1/repos/signed/packages?dist=el9", bytes.NewReader(orig), auth); code != http.StatusConflict ||
		!strings.Contains(string(body), `"code":"exists"`) {
		t.Errorf("the same rpm again, held without a content hash: %d %s", code, body)
	}

	var kept string
	must(t, db.QueryRowContext(t.Context(), `SELECT content_hash FROM packages WHERE dist = 'el9'`).Scan(&kept))
	if want, _ := (rpm.Format{}).ContentDigest(bytes.NewReader(orig)); kept != want {
		t.Errorf("the content hash worked out is %q, not %q", kept, want)
	}

	// Off keeps the file as it came.
	if code, _ := a.raw("PATCH", "/api/v1/repos/signed", tok, p.ID, map[string]any{"sign_packages": "off"}); code != http.StatusOK {
		t.Fatalf("off: %d", code)
	}

	if code, body := send(t, srv, "POST", "/api/v1/repos/signed/packages?dist=el8", bytes.NewReader(orig), auth); code != http.StatusCreated ||
		!strings.Contains(string(body), sha256Hex(orig)) {
		t.Errorf("an upload with signing off: %d %s", code, body)
	}
}

func rpmHeaderSignature(t *testing.T, file []byte) []byte {
	t.Helper()
	sig, err := rpm.HeaderSignature(bytes.NewReader(file))
	if err != nil || sig == nil {
		t.Fatalf("no header signature: %v", err)
	}

	return sig
}

// A pacman repository signs every package beside its file and its databases, all with the repository's key, and
// serves an any package and its signature from each architecture's directory.
func TestPublishPacman(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "pacman")
	tok := member(t, st, a, p, permission.All)
	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "tools", "visibility": "public"}); code != http.StatusCreated ||
		out["repo"].(map[string]any)["sign_packages"] != "all" {
		t.Fatalf("create: %d %v", code, out)
	}

	for _, f := range []string{"hello.pkg.tar.zst", "hello-doc.pkg.tar.zst"} {
		if code, body := send(t, srv, "POST", "/api/v1/repos/tools/packages", bytes.NewReader(fixture(t, f)), auth); code != http.StatusCreated {
			t.Fatalf("upload %s: %d %s", f, code, body)
		}
	}

	if n, err := publish.New(rt).Once(t.Context()); err != nil || n != 1 {
		t.Fatalf("publish: %d %v", n, err)
	}

	root := "/r/" + p.Name + "/tools/"
	base := root + "arch/"
	_, key := send(t, srv, "GET", root+"key.asc", nil, nil)
	verifier, err := pgp.ParsePublic(string(key))
	must(t, err)

	_, db := send(t, srv, "GET", base+"x86_64/tools.db", nil, nil)
	_, dbSig := send(t, srv, "GET", base+"x86_64/tools.db.sig", nil, nil)
	if err := verifier.Verify(db, dbSig); err != nil {
		t.Errorf("tools.db.sig: %v", err)
	}

	for file, data := range map[string][]byte{
		"x86_64/hello-pkgyard-1:1.2.3~rc1-2-x86_64.pkg.tar.zst":  fixture(t, "hello.pkg.tar.zst"),
		"x86_64/hello-pkgyard-doc-1:1.2.3~rc1-2-any.pkg.tar.zst": fixture(t, "hello-doc.pkg.tar.zst"),
	} {
		code, served := send(t, srv, "GET", base+file, nil, nil)
		_, sig := send(t, srv, "GET", base+file+".sig", nil, nil)
		if code != http.StatusOK || !bytes.Equal(served, data) || verifier.Verify(data, sig) != nil {
			t.Errorf("%s: %d, signature %v", file, code, verifier.Verify(data, sig))
		}
	}
}

// An apk repository needs an RSA key, serves its public half as apk keeps it, and signs each APKINDEX with it.
func TestPublishAPK(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "apk")
	tok := member(t, st, a, p, permission.All)
	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}

	_, out := a.call("POST", "/api/v1/keys", tok, p.ID, map[string]any{"name": "rsa", "algorithm": "rsa4096"})
	fpr := out["key"].(map[string]any)["fingerprint"].(string)
	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "alp", "visibility": "public",
		"signing_key": "rsa"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	if code, body := send(t, srv, "POST", "/api/v1/repos/alp/packages?dist=v3.20", bytes.NewReader(fixture(t, "hello.apk")), auth); code != http.StatusCreated {
		t.Fatalf("upload: %d %s", code, body)
	}

	if n, err := publish.New(rt).Once(t.Context()); err != nil || n != 1 {
		t.Fatalf("publish: %d %v", n, err)
	}

	root := "/r/" + p.Name + "/alp/"
	base := root + "apk/"
	name := pgp.RSAKeyName(fpr)
	code, pemData := send(t, srv, "GET", root+name, nil, nil)
	block, _ := pem.Decode(pemData)
	if code != http.StatusOK || block == nil {
		t.Fatalf("%s: %d %s", name, code, pemData)
	}

	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	must(t, err)

	_, index := send(t, srv, "GET", base+"v3.20/main/x86_64/APKINDEX.tar.gz", nil, nil)
	sigName, sig, body := apkSegments(t, index)
	digest := sha1.Sum(body) //nolint:gosec // the format's digest.
	if sigName != ".SIGN.RSA."+name || rsa.VerifyPKCS1v15(pub.(*rsa.PublicKey), crypto.SHA1, digest[:], sig) != nil {
		t.Errorf("the APKINDEX signature: %s, %v", sigName, rsa.VerifyPKCS1v15(pub.(*rsa.PublicKey), crypto.SHA1, digest[:], sig))
	}
}

// apkSegments splits a signed APKINDEX.tar.gz into the signature entry's name and bytes and the index segment as
// it is compressed.
func apkSegments(t *testing.T, data []byte) (string, []byte, []byte) {
	t.Helper()
	br := bytes.NewReader(data)
	z, err := gzip.NewReader(br)
	must(t, err)
	z.Multistream(false)
	tr := tar.NewReader(z)
	h, err := tr.Next()
	must(t, err)
	sig, _ := io.ReadAll(tr)
	_, _ = io.Copy(io.Discard, z)

	return h.Name, sig, data[len(data)-br.Len():]
}

// A repository that keeps one version keeps the newest by the format's order, whatever came last, and publishes
// that one alone.
func TestRetention(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "keep")
	tok := member(t, st, a, p, permission.All)
	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "stable", "visibility": "public"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	if code, _ := a.raw("PATCH", "/api/v1/repos/stable", tok, p.ID, map[string]any{"keep_versions": 1}); code != http.StatusOK {
		t.Fatalf("keep 1: %d", code)
	}

	// The newer version first, the older after it: the order of versions decides, not the order of uploads.
	for _, f := range []string{"hello-new.deb", "hello.deb", "hello-doc.deb"} {
		if code, body := send(t, srv, "POST", "/api/v1/repos/stable/packages?dist=bookworm", bytes.NewReader(fixture(t, f)), auth); code != http.StatusCreated {
			t.Fatalf("upload %s: %d %s", f, code, body)
		}
	}

	if _, err := publish.New(rt).Once(t.Context()); err != nil {
		t.Fatal(err)
	}

	_, out := a.call("GET", "/api/v1/repos/stable/packages", tok, p.ID, nil)
	var versions []string
	for _, k := range out["packages"].([]any) {
		m := k.(map[string]any)
		versions = append(versions, m["name"].(string)+" "+m["version"].(string))
	}

	if len(versions) != 2 || !slices.Contains(versions, "hello-pkgyard 1:1.2.4-2") || !slices.Contains(versions, "hello-pkgyard-doc 1:1.2.3~rc1-2") {
		t.Errorf("kept: %v", versions)
	}

	_, packages := send(t, srv, "GET", "/r/"+p.Name+"/stable/apt/dists/bookworm/main/binary-amd64/Packages", nil, nil)
	if strings.Contains(string(packages), "1.2.3~rc1-2_amd64") || !strings.Contains(string(packages), "Version: 1:1.2.4-2") {
		t.Errorf("Packages:\n%s", packages)
	}
}

// A republished rpm release keeps serving the repodata its old repomd.xml names until the grace is over, and the
// sweep then drops it and collects every blob nothing names, a deleted package's file among them.
func TestSupersededIndexAndGarbage(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "gc")
	tok := member(t, st, a, p, permission.All)
	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	pub := publish.New(rt)
	ctx := t.Context()

	_, _ = a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "tools", "visibility": "public",
		"sign_packages": "off"})
	upload := func(f string) string {
		_, body := send(t, srv, "POST", "/api/v1/repos/tools/packages?dist=el9", bytes.NewReader(fixture(t, f)), auth)
		var out struct {
			Package struct {
				ID string `json:"id"`
			} `json:"package"`
		}
		_ = json.Unmarshal(body, &out)

		return out.Package.ID
	}

	upload("hello.rpm")
	_, err = pub.Once(ctx)
	must(t, err)

	base := "/r/" + p.Name + "/tools/rpm/el9/x86_64/repodata/"
	_, repomd := send(t, srv, "GET", base+"repomd.xml", nil, nil)
	old := regexp.MustCompile(`repodata/([0-9a-f]{64}-primary\.xml\.gz)`).FindSubmatch(repomd)
	if old == nil {
		t.Fatalf("repomd: %s", repomd)
	}

	doc := upload("hello-doc.rpm")
	_, err = pub.Once(ctx)
	must(t, err)

	if _, now := send(t, srv, "GET", base+"repomd.xml", nil, nil); bytes.Equal(now, repomd) {
		t.Fatal("the index was not rebuilt")
	}

	if code, _ := send(t, srv, "GET", base+string(old[1]), nil, nil); code != http.StatusOK {
		t.Errorf("the old primary.xml right after a republish: %d", code)
	}

	n, err := st.Publish.DropSuperseded(ctx, time.Now().Add(time.Minute))
	must(t, err)
	if code, _ := send(t, srv, "GET", base+string(old[1]), nil, nil); n == 0 || code != http.StatusNotFound {
		t.Errorf("after the grace: %d dropped, served %d", n, code)
	}

	// A deleted package's file and the dropped index files go, what is published stays.
	_, out := a.call("GET", "/api/v1/repos/tools/packages/"+doc, tok, p.ID, nil)
	docHash := out["package"].(map[string]any)["sha256"].(string)
	if code, _ := a.raw("DELETE", "/api/v1/repos/tools/packages/"+doc, tok, p.ID, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}

	deleted, _, err := publish.CollectGarbage(ctx, rt, time.Now().Add(time.Minute))
	must(t, err)
	if _, err := store.Stat(ctx, docHash); deleted < 2 || !errors.Is(err, blob.ErrNotFound) {
		t.Errorf("collected %d, the deleted package's blob: %v", deleted, err)
	}

	if code, _ := send(t, srv, "GET", base+"repomd.xml", nil, nil); code != http.StatusOK {
		t.Errorf("the published index after a collection: %d", code)
	}

	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/tools/rpm/el9/x86_64/Packages/h/hello-pkgyard-1.2.3~rc1-2.x86_64.rpm", nil, nil); code != http.StatusOK {
		t.Errorf("a kept package after a collection: %d", code)
	}
}
