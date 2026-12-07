# go-anything profile hook for Ruby, loaded with -r through RUBYOPT.
#
# It traces calls and returns of methods defined in files under the repo, and at
# exit writes [file, line, name, calls, self_ns, total_ns] rows as JSON to
# GO_ANYTHING_PROFILE_OUT with the process id appended. Tracing slows the run
# down, so the times are relative, not absolute.
require 'json'

module GoAnythingProfile
  ROOT = begin
    File.realpath(ENV.fetch('GO_ANYTHING_PROFILE_ROOT', Dir.pwd))
  rescue SystemCallError
    Dir.pwd
  end
  OUT = ENV.fetch('GO_ANYTHING_PROFILE_OUT', '')
  STATS = Hash.new { |h, k| h[k] = { calls: 0, self_ns: 0, total_ns: 0, line: 0 } }
  FRAMES = []
  INSIDE = {}

  def self.inside?(path)
    return INSIDE[path] if INSIDE.key?(path)

    INSIDE[path] =
      begin
        real = File.realpath(path)
        real.start_with?("#{ROOT}/") && !real.include?('/gems/') && !real.include?('/vendor/')
      rescue SystemCallError
        false
      end
  end

  def self.now
    Process.clock_gettime(Process::CLOCK_MONOTONIC, :nanosecond)
  end

  def self.enter(tp)
    path = tp.path
    return unless path && inside?(path)

    FRAMES << [[path, tp.callee_id.to_s, tp.lineno], now, 0]
  end

  def self.leave(tp)
    path = tp.path
    return unless path && inside?(path) && !FRAMES.empty?

    key, started, child = FRAMES.pop
    elapsed = now - started
    s = STATS[key]
    s[:calls] += 1
    s[:self_ns] += elapsed - child
    s[:total_ns] += elapsed
    s[:line] = key[2]
    FRAMES.last[2] += elapsed unless FRAMES.empty?
  end

  def self.dump
    rows = STATS.map do |(path, name, _line), s|
      rel = File.realpath(path).delete_prefix("#{ROOT}/")
      [rel, s[:line], name, s[:calls], s[:self_ns], s[:total_ns]]
    end
    File.write("#{OUT}.#{Process.pid}", JSON.generate(rows))
  end
end

unless GoAnythingProfile::OUT.empty?
  TracePoint.new(:call) { |tp| GoAnythingProfile.enter(tp) }.enable
  TracePoint.new(:return) { |tp| GoAnythingProfile.leave(tp) }.enable
  at_exit { GoAnythingProfile.dump }
end
