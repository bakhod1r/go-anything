#!/bin/sh
set -e
mkdir -p probe
cat > probe/Probe.csproj <<'XML'
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net8.0</TargetFramework>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
  <ItemGroup>
    <Compile Include="Probe.cs" />
    <Compile Include="../src/Text.cs" />
    <Compile Include="../go/*/bindings/**/*.cs" />
  </ItemGroup>
</Project>
XML
printf 'public static class Probe { public static void Main() { System.Console.WriteLine(Text.Truncate("Hello", 0)); } }\n' > probe/Probe.cs
dotnet run --project probe/Probe.csproj
