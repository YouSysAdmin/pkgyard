#!/usr/bin/env bash
# Builds the gems the gem tests read, with gem build in a Ruby container. Run from the repository root after
# changing what the tests expect. SOURCE_DATE_EPOCH keeps the bytes, so the digests the tests name stay.
set -euo pipefail

out=internal/domain/gem/testdata
mkdir -p "$out"
docker run --rm -e SOURCE_DATE_EPOCH=1767225600 -v "$PWD/$out:/out" ruby:3.3-slim sh -euc '
  mkdir -p /src/lib && cd /src
  echo "module HelloPkgyard; def self.hi = \"hello from a private gem\"; end" >lib/hello_pkgyard.rb
  cat >hello-pkgyard.gemspec <<SPEC
Gem::Specification.new do |s|
  s.name = "hello-pkgyard"
  s.version = ENV.fetch("V", "1.2.3")
  s.summary = "A gem for the pkgyard tests."
  s.authors = ["Pkgyard Tests"]
  s.license = "MIT"
  s.files = ["lib/hello_pkgyard.rb"]
  s.required_ruby_version = ">= 3.0"
  s.add_dependency "rack", ">= 2.0", "< 4"
  s.add_development_dependency "rake", "~> 13.0"
end
SPEC
  gem build -q hello-pkgyard.gemspec -o /out/hello-pkgyard-1.2.3.gem
  V=1.3.0 gem build -q hello-pkgyard.gemspec -o /out/hello-pkgyard-1.3.0.gem
'
ls -l "$out"
