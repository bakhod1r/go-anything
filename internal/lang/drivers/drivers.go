package drivers

import _ "embed"

//go:embed node/driver.mjs
var node string

//go:embed node/capture.mjs
var nodeCapture string

//go:embed node/capture_hooks.mjs
var nodeCaptureHooks string

//go:embed python/driver.py
var python string

//go:embed python/capture_site.py
var pythonCapture string

//go:embed python/profile_site.py
var pythonProfile string

//go:embed ruby/driver.rb
var ruby string

//go:embed ruby/capture.rb
var rubyCapture string

//go:embed ruby/profile.rb
var rubyProfile string

//go:embed jvm/Driver.java
var jvm string

//go:embed dotnet/Program.cs
var dotnetProgram string

//go:embed dotnet/Harness.csproj
var dotnetProject string

//go:embed php/driver.php
var php string

//go:embed php/capture.php
var phpCapture string

// Ruby returns the source of the Ruby driver, driver.rb.
func Ruby() []byte { return []byte(ruby) }

// RubyCapture returns capture.rb, the -r preload that records calls.
func RubyCapture() []byte { return []byte(rubyCapture) }

// RubyProfile returns profile.rb, the -r preload that profiles with TracePoint.
func RubyProfile() []byte { return []byte(rubyProfile) }

// JVM returns the source of the driver for Java and Kotlin, Driver.java.
func JVM() []byte { return []byte(jvm) }

// DotnetProgram returns Program.cs, the C# driver compiled into the harness.
func DotnetProgram() []byte { return []byte(dotnetProgram) }

// DotnetProject returns Harness.csproj.
func DotnetProject() []byte { return []byte(dotnetProject) }

// PHP returns the source of the PHP driver, driver.php.
func PHP() []byte { return []byte(php) }

// PHPCapture returns capture.php, the auto_prepend_file that records calls.
func PHPCapture() []byte { return []byte(phpCapture) }

// Node returns the source of the Node.js driver, driver.mjs.
func Node() []byte { return []byte(node) }

// NodeCapture returns capture.mjs, the --import preload that records calls.
func NodeCapture() []byte { return []byte(nodeCapture) }

// NodeCaptureHooks returns capture_hooks.mjs, the module hooks capture.mjs registers.
func NodeCaptureHooks() []byte { return []byte(nodeCaptureHooks) }

// Python returns the source of the Python driver, driver.py.
func Python() []byte { return []byte(python) }

// PythonCapture returns the sitecustomize.py that records calls.
func PythonCapture() []byte { return []byte(pythonCapture) }

// PythonProfile returns the sitecustomize.py that runs cProfile.
func PythonProfile() []byte { return []byte(pythonProfile) }
