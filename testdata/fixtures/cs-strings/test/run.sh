#!/bin/sh
# Run the fixture's tests. The project lists go/*/bindings through ../go, a link made here.
set -e
ln -sfn "$(pwd)/go" test/go
dotnet run --project test/Tests.csproj
