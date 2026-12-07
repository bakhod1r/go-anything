# go-anything capture preload for Ruby. It is loaded with -r into every Ruby
# process a test command starts (through RUBYOPT). When the unit defines one of
# its exports it prepends a wrapper that appends each call, as an input line, to
# GO_ANYTHING_CAPTURE_OUT. No file of the original is changed.
require_relative 'driver'

module GoAnythingCapture
  UNIT = begin
    File.realpath(ENV.fetch('GO_ANYTHING_CAPTURE_UNIT', ''))
  rescue SystemCallError
    ''
  end
  NAMES = ENV.fetch('GO_ANYTHING_CAPTURE_EXPORTS', '').split(',').reject(&:empty?)
  OUT = ENV.fetch('GO_ANYTHING_CAPTURE_OUT', '')

  def self.record(name, args)
    enc = args.map { |a| GoAnythingDriver.encode(a) }
    File.open(OUT, 'a') { |f| f.write(%({"fn":#{GoAnythingDriver.enc_str(name)},"args":[#{enc.join(',')}]}\n)) }
  rescue StandardError
    nil # an argument that cannot be recorded is skipped, never fatal
  end

  def self.wrap(name)
    mod = Module.new
    mod.send(:define_method, name) do |*args, &blk|
      GoAnythingCapture.record(name.to_s, args)
      super(*args, &blk)
    end
    mod.send(:private, name)
    Object.prepend(mod)
  end

  # Hook turns the definition of an export in the unit into a wrapped method.
  module Hook
    def method_added(name)
      super
      return unless self == Object && NAMES.include?(name.to_s)

      loc = caller_locations(1, 1)&.first
      path = loc && (loc.absolute_path || loc.path)
      return unless path && File.realpath(path) == UNIT

      GoAnythingCapture.wrap(name)
    rescue SystemCallError
      nil
    end
  end
end

Object.singleton_class.prepend(GoAnythingCapture::Hook) if !GoAnythingCapture::UNIT.empty? && !GoAnythingCapture::OUT.empty?
