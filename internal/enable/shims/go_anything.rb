# go-anything shim for Ruby.
#
# `go-anything enable` copies this file to go/<unit>/bindings/go_anything.rb and
# calls GoAnything.bind from the block it appends to the unit. Do not edit the
# copy: run `go-anything enable` again to refresh it.
#
# GO_ANYTHING_MODE        go (default), shadow or original
# GO_ANYTHING_UNIT_<U>    the same, for one unit (U is the unit directory name in capitals)
# GO_ANYTHING_TRACE=1     log every call to stderr
# GO_ANYTHING_SYNC=spawn  start the worker for every call instead of keeping one
require 'json'
require 'set'
require 'time'
require 'fileutils'

module GoAnything
  UNIT = '__GA_UNIT__'
  HERE = __dir__
  UNIT_DIR = File.dirname(HERE)
  WORKER = ENV['GO_ANYTHING_WORKER'] || File.join(File.dirname(UNIT_DIR), 'bin', "#{UNIT}-worker")
  TWO63 = 2**63

  class Unencodable < StandardError; end
  class Error < RuntimeError; end
  module Raised; end

  @mutex = Mutex.new
  @next_id = 0
  @proc = nil
  @logged = Hash.new(0)

  class << self
    # ---------- tagged value codec ----------
    def enc_str(s)
      if s.encoding == Encoding::BINARY
        raise Unencodable, 'binary strings are sent as bytes' unless s.ascii_only?

        s = s.dup.force_encoding(Encoding::UTF_8)
      elsif s.encoding != Encoding::UTF_8
        s = s.encode(Encoding::UTF_8)
      end
      raise Unencodable, 'string is not valid UTF-8' unless s.valid_encoding?

      JSON.generate(s)
    end

    def enc_float(f)
      return '{"$t":"nan"}' if f.nan?
      return(f.positive? ? '{"$t":"inf"}' : '{"$t":"-inf"}') if f.infinite?
      return '{"$t":"-0"}' if f.zero? && (1.0 / f).negative?

      f.to_s
    end

    def encode(v, stack = [])
      case v
      when nil then 'null'
      when true then 'true'
      when false then 'false'
      when Integer then (-TWO63 <= v && v < TWO63) ? v.to_s : %({"$t":"int","v":"#{v}"})
      when Float then enc_float(v)
      when Symbol then enc_str(v.to_s)
      when String
        v.encoding == Encoding::BINARY && !v.ascii_only? ? %({"$t":"bytes","b64":"#{[v].pack('m0')}"}) : enc_str(v)
      when Time then %({"$t":"date","v":"#{v.getutc.strftime('%Y-%m-%dT%H:%M:%S.%NZ')}"})
      else
        raise Unencodable, 'cyclic value' if stack.any? { |s| s.equal?(v) }

        encode_container(v, stack + [v])
      end
    end

    def encode_container(v, stack)
      case v
      when Array then '[' + v.map { |x| encode(x, stack) }.join(',') + ']'
      when Set then %({"$t":"set","items":[#{v.map { |x| encode(x, stack) }.sort.join(',')}],"ordered":false})
      when Hash
        if v.keys.all? { |k| k.is_a?(String) || k.is_a?(Symbol) }
          fields = v.map { |k, x| [enc_str(k.to_s), encode(x, stack)] }
          if v.key?('$t') || v.key?(:'$t')
            %({"$t":"object","entries":[#{fields.map { |k, x| "[#{k},#{x}]" }.join(',')}]})
          else
            '{' + fields.map { |k, x| "#{k}:#{x}" }.join(',') + '}'
          end
        else
          %({"$t":"map","entries":[#{v.map { |k, x| "[#{encode(k, stack)},#{encode(x, stack)}]" }.join(',')}]})
        end
      else
        ivars = v.instance_variables
        raise Unencodable, "#{v.class} values cannot be sent to the Go port" if ivars.empty? || v.respond_to?(:call)

        fields = ivars.map { |iv| "#{enc_str(iv.to_s.delete_prefix('@'))}:#{encode(v.instance_variable_get(iv), stack)}" }
        %({"$t":"instance","class":#{enc_str(v.class.name || v.class.to_s)},"fields":{#{fields.join(',')}}})
      end
    end

    def decode(j)
      case j
      when Array then j.map { |x| decode(x) }
      when Hash
        return decode_tagged(j) if j.first && j.first[0] == '$t'

        j.each_with_object({}) { |(k, v), h| h[k] = decode(v) }
      else j
      end
    end

    def decode_tagged(j)
      case j['$t']
      when 'nan' then Float::NAN
      when 'inf' then Float::INFINITY
      when '-inf' then -Float::INFINITY
      when '-0' then -0.0
      when 'undefined' then nil
      when 'int', 'bigint' then Integer(j['v'])
      when 'bytes' then j['b64'].unpack1('m').b
      when 'date' then Time.iso8601(j['v'])
      when 'tuple' then j['items'].map { |x| decode(x) }
      when 'set' then Set.new(j['items'].map { |x| decode(x) })
      when 'map' then j['entries'].each_with_object({}) { |(k, v), h| h[decode(k)] = decode(v) }
      when 'object' then j['entries'].each_with_object({}) { |(k, v), h| h[k] = decode(v) }
      when 'instance' then j['fields'].each_with_object({}) { |(k, v), h| h[k] = decode(v) }
      else raise ArgumentError, "unknown tag #{j['$t']}"
      end
    end

    # ---------- mode, trace ----------
    def mode
      per = ENV["GO_ANYTHING_UNIT_#{UNIT.upcase.gsub(/[^A-Z0-9]/, '_')}"]
      m = (per.to_s.empty? ? ENV['GO_ANYTHING_MODE'] : per).to_s.downcase
      m = 'go' if m.empty?
      raise Error, %(go-anything: unknown mode "#{m}" (use go, shadow or original)) unless %w[go shadow original].include?(m)

      m
    end

    def trace(fn, via)
      return unless ENV['GO_ANYTHING_TRACE']

      warn "go-anything: #{UNIT}.#{fn} -> #{via}"
    end

    def fail!(msg)
      raise Error, "go-anything: #{msg} (set GO_ANYTHING_MODE=original to bypass the Go port)"
    end

    # ---------- the worker ----------
    def start
      @proc = IO.popen([WORKER], 'r+', chdir: UNIT_DIR)
      @proc.sync = true
      at_exit { stop }
    end

    def stop
      return unless @proc

      begin
        @proc.close_write
        @proc.close
      rescue StandardError
        nil
      end
      @proc = nil
    end

    def call_worker(fn, encoded)
      fail!("the Go worker #{WORKER} is missing; run `go-anything build go/#{UNIT}`") unless File.exist?(WORKER)

      @mutex.synchronize do
        @next_id += 1
        line = %({"id":#{@next_id},"fn":#{JSON.generate(fn)},"args":[#{encoded.join(',')}]}\n)
        if ENV['GO_ANYTHING_SYNC'] == 'spawn'
          answer = IO.popen([WORKER], 'r+', chdir: UNIT_DIR) do |io|
            io.write(line)
            io.close_write
            io.gets
          end
        else
          start if @proc.nil? || @proc.closed?
          @proc.write(line)
          answer = @proc.gets
        end
        fail!('the Go worker gave no answer') if answer.nil? || answer.strip.empty?

        JSON.parse(answer)
      end
    end

    def go_outcome(name, encoded)
      resp = call_worker(name, encoded)
      fail!("the Go port panicked in #{name}: #{resp['panic']}") unless resp['panic'].to_s.empty?

      resp
    end

    def make_error(type, message)
      cls = begin
        Object.const_get(type)
      rescue NameError
        nil
      end
      if cls.is_a?(Class) && cls <= Exception
        begin
          return cls.new(message)
        rescue StandardError
          nil
        end
      end
      safe = type.gsub(/[^A-Za-z0-9_]/, '_').sub(/\A[^A-Z]/) { |c| "E#{c}" }
      cls = Raised.const_defined?(safe, false) ? Raised.const_get(safe) : Raised.const_set(safe, Class.new(StandardError))
      cls.new(message)
    end

    def copy_back(args, after)
      return unless after.is_a?(Array) && after.length == args.length

      args.zip(after).each do |cur, raw|
        nxt = decode(raw)
        if cur.is_a?(Array) && nxt.is_a?(Array) || cur.is_a?(Hash) && nxt.is_a?(Hash) || cur.is_a?(String) && nxt.is_a?(String)
          cur.replace(nxt) unless cur.frozen?
        end
      end
    end

    def via_go(name, args)
      encoded = begin
        args.map { |a| encode(a) }
      rescue Unencodable => e
        fail!("#{name}: #{e.message}")
      end
      resp = go_outcome(name, encoded)
      copy_back(args, resp['args_after'])
      $stdout.write(resp['stdout']) unless resp['stdout'].to_s.empty?
      err = (resp['result'] || {})['err']
      raise make_error(err['type'], err['message']) if err

      decode(resp['result']['ok'])
    end

    # ---------- shadow mode ----------
    def shadow_log(entry)
      dir = File.join(UNIT_DIR, '.go-anything')
      FileUtils.mkdir_p(dir)
      File.open(File.join(dir, 'shadow.jsonl'), 'a') { |f| f.write(JSON.generate(entry) + "\n") }
    rescue StandardError
      nil
    end

    def key(ok, err_type)
      return "err:#{err_type}" if err_type

      begin
        "ok:#{encode(ok)}"
      rescue Unencodable
        'ok:unencodable'
      end
    end

    def shadow_finish(name, encoded, ok, thrown)
      orig_key = key(ok, thrown && (thrown.class.name || thrown.class.to_s))
      begin
        resp = go_outcome(name, encoded)
        err = (resp['result'] || {})['err']
        go_key = key(err ? nil : decode(resp['result']['ok']), err && err['type'])
        @logged[name] += 1
        if orig_key != go_key
          shadow_log('v' => 1, 'unit' => UNIT, 'fn' => name, 'match' => false, 'args' => encoded.map { |x| JSON.parse(x) },
                     'original' => orig_key, 'go' => go_key)
        elsif @logged[name] <= 20
          shadow_log('v' => 1, 'unit' => UNIT, 'fn' => name, 'match' => true)
        end
      rescue StandardError => e
        shadow_log('v' => 1, 'unit' => UNIT, 'fn' => name, 'match' => false, 'error' => e.message)
      end
      raise thrown if thrown

      ok
    end

    # ---------- binding ----------
    # dispatch runs one call: through Go, through the original, or both.
    def dispatch(name, args)
      m = mode
      if m == 'original'
        trace(name, 'original')
        return yield
      end
      if m == 'shadow'
        trace(name, 'shadow')
        encoded = begin
          args.map { |a| encode(a) }
        rescue Unencodable
          nil
        end
        return yield if encoded.nil?

        begin
          result = yield
        rescue StandardError => e
          return shadow_finish(name, encoded, nil, e)
        end
        return shadow_finish(name, encoded, result, nil)
      end
      trace(name, 'go')
      via_go(name, args)
    end

    # bind prepends wrappers for the named top-level methods to Object.
    # bind_module routes the singleton methods of a module or class (def self.x, module_function) through the
    # worker under their full name, "Owner.method".
    def bind_module(owner, names)
      mod = Module.new
      names.each do |n|
        full = "#{owner.name}.#{n}"
        mod.send(:define_method, n) do |*args, &blk|
          GoAnything.dispatch(full, args) { super(*args, &blk) }
        end
      end
      owner.singleton_class.prepend(mod)
    end

    def bind(names)
      mod = Module.new
      names.each do |n|
        name = n.to_s
        mod.send(:define_method, n) do |*args, &blk|
          GoAnything.dispatch(name, args) { super(*args, &blk) }
        end
        mod.send(:private, n)
      end
      Object.prepend(mod)
    end

    # call_go always runs the Go port; bench uses it to time the bridge.
    def call_go(name, args)
      via_go(name.to_s, args.to_a)
    end
  end
end
