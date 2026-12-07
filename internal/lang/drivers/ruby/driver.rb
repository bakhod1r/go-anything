# go-anything driver for Ruby. A copy lives in go/<unit>/.go-anything/.
#
# Subcommands: exports, record, serve, bench, scan. Standard library only.
# Units are files whose top-level `def`s are the exports.
require 'json'
require 'set'
require 'ripper'
require 'stringio'
require 'time'
require 'timeout'

# The protocol goes to a private copy of stdout; whatever the unit writes to
# fd 1 afterwards goes to stderr.
unless ENV['GO_ANYTHING_CAPTURE_CHILD'] == '1' # capture.rb only borrows the codec
  REAL_OUT = $stdout.dup
  REAL_OUT.sync = true
  $stdout.reopen($stderr)
end

module GoAnythingDriver
  class Unencodable < StandardError; end
  class Drop < StandardError; end
  # CallTimeout is raised by the per-call timer; it is not a StandardError so the original cannot rescue it by accident.
  class CallTimeout < Exception; end # rubocop:disable Lint/InheritException

  TWO63 = 2**63
  BEGIN_MARK = '>>> go-anything:'
  END_MARK = '<<< go-anything:'

  module_function

  def call_timeout
    Float(ENV.fetch('GO_ANYTHING_CALL_TIMEOUT', '5'))
  rescue ArgumentError
    5.0
  end

  # ---------- tagged value codec ----------
  def enc_str(s)
    if s.encoding == Encoding::BINARY
      raise Unencodable, 'binary strings are recorded as bytes' unless s.ascii_only?

      s = s.dup.force_encoding(Encoding::UTF_8)
    elsif s.encoding != Encoding::UTF_8
      s = s.encode(Encoding::UTF_8)
    end
    raise Unencodable, 'string is not valid UTF-8' unless s.valid_encoding?

    JSON.generate(s)
  rescue EncodingError
    raise Unencodable, 'string is not valid UTF-8'
  end

  def enc_float(f)
    return '{"$t":"nan"}' if f.nan?
    return(f.positive? ? '{"$t":"inf"}' : '{"$t":"-inf"}') if f.infinite?
    return '{"$t":"-0"}' if f.zero? && (1.0 / f).negative?

    f.to_s
  end

  def class_name(o)
    o.class.name || o.class.to_s
  end

  def encode(v, stack = [])
    case v
    when nil then 'null'
    when true then 'true'
    when false then 'false'
    when Integer
      (-TWO63 <= v && v < TWO63) ? v.to_s : %({"$t":"int","v":"#{v}"})
    when Float then enc_float(v)
    when Symbol then enc_str(v.to_s)
    when String
      if v.encoding == Encoding::BINARY && !v.ascii_only?
        %({"$t":"bytes","b64":"#{[v].pack('m0')}"})
      else
        enc_str(v)
      end
    when Time
      %({"$t":"date","v":"#{v.getutc.strftime('%Y-%m-%dT%H:%M:%S.%NZ')}"})
    else
      raise Unencodable, 'cyclic value' if stack.any? { |s| s.equal?(v) }

      stack += [v]
      encode_container(v, stack)
    end
  end

  def encode_container(v, stack)
    case v
    when Array
      '[' + v.map { |x| encode(x, stack) }.join(',') + ']'
    when Set
      items = v.map { |x| encode(x, stack) }.sort
      %({"$t":"set","items":[#{items.join(',')}],"ordered":false})
    when Hash
      if v.keys.all? { |k| k.is_a?(String) || k.is_a?(Symbol) }
        fields = v.map { |k, x| [enc_str(k.to_s), encode(x, stack)] }
        if v.key?('$t') || v.key?(:'$t')
          %({"$t":"object","entries":[#{fields.map { |k, x| "[#{k},#{x}]" }.join(',')}]})
        else
          '{' + fields.map { |k, x| "#{k}:#{x}" }.join(',') + '}'
        end
      else
        entries = v.map { |k, x| "[#{encode(k, stack)},#{encode(x, stack)}]" }
        %({"$t":"map","entries":[#{entries.join(',')}]})
      end
    else
      ivars = v.instance_variables
      raise Unencodable, "#{class_name(v)} values cannot be recorded" if ivars.empty? || v.respond_to?(:call)

      fields = ivars.map { |iv| "#{enc_str(iv.to_s.delete_prefix('@'))}:#{encode(v.instance_variable_get(iv), stack)}" }
      %({"$t":"instance","class":#{enc_str(class_name(v))},"fields":{#{fields.join(',')}}})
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

  # ---------- source helpers ----------
  def strip_block(source)
    return source unless source.include?(BEGIN_MARK)

    out = []
    inside = false
    source.each_line do |line|
      if !inside && line.include?(BEGIN_MARK)
        inside = true
      elsif inside && line.include?(END_MARK)
        inside = false
      elsif !inside
        out << line
      end
    end
    out.join
  end

  def rel_of(unit, repo)
    unit.sub(%r{\A#{Regexp.escape(repo)}/?}, '')
  end

  # ---------- hints ----------
  CALLBACK_NAME = /\A(cb|callback|fn|func|handler|listener|predicate|reducer|mapper|comparator|on_\w+)\z/.freeze
  MUTATORS = %w[<< push append concat insert unshift prepend pop shift clear replace delete delete_at delete_if
                keep_if map! select! reject! sort! reverse! uniq! compact! flatten! shuffle! rotate! store
                merge! update gsub! sub! upcase! downcase! capitalize! strip! chomp! squeeze! slice! fill].freeze
  PRINTERS = %w[puts print p pp printf putc].freeze

  def hint_of_type(text)
    return 'any' if text.nil?

    t = text.strip
    nullable = !t.sub!(/\A\?/, '').nil?
    if t.match?(/,|\|/)
      parts = t.split(/\s*[,|]\s*/)
      nullable ||= parts.include?('nil')
      t = parts.reject { |x| x == 'nil' }.first || 'any'
    end
    h =
      case t
      when 'String', 'Symbol' then 'string'
      when 'Integer', 'Fixnum', 'Bignum' then 'int'
      when 'Float' then 'float'
      when 'Numeric' then 'number'
      when 'Boolean', 'TrueClass', 'FalseClass', 'true', 'false' then 'bool'
      when 'Hash' then 'dict'
      when 'Set' then 'set'
      when /\AArray<(.+)>\z/ then "list<#{hint_of_type(Regexp.last_match(1))}>"
      when /\A(.+)\[\]\z/ then "list<#{hint_of_type(Regexp.last_match(1))}>"
      when 'Array' then 'list<any>'
      when 'Proc', 'Method', 'Lambda' then 'function'
      else 'any'
      end
    nullable && h != 'any' && !h.end_with?('?') ? "#{h}?" : h
  end

  def literal_hint(v)
    case v
    when true, false then 'bool'
    when Integer then 'int'
    when Float then 'float'
    when String then 'string'
    when Array then 'list<any>'
    when Hash then 'dict'
    else 'any'
    end
  end

  # yard_tags reads @param and @return tags from the comment block above line (1-based).
  def yard_tags(lines, line)
    params = {}
    ret = nil
    i = line - 2
    block = []
    while i >= 0 && lines[i] =~ /\A\s*#/
      block.unshift(lines[i])
      i -= 1
    end
    block.each do |l|
      if l =~ /@param\s+(?:\[([^\]]+)\]\s+(\w+)|(\w+)\s+\[([^\]]+)\])/
        params[Regexp.last_match(2) || Regexp.last_match(3)] = Regexp.last_match(1) || Regexp.last_match(4)
      elsif l =~ /@return\s+\[([^\]]+)\]/
        ret = Regexp.last_match(1)
      end
    end
    [params, ret]
  end

  # lit evaluates a literal default in a Ripper tree. It returns [true, value] or [false, nil].
  def lit(n)
    return [false, nil] unless n.is_a?(Array)

    case n[0]
    when :@int then [true, Integer(n[1].delete('_'), exception: false) || n[1].to_i(0)]
    when :@float then [true, n[1].to_f]
    when :var_ref
      case n[1][1]
      when 'nil' then [true, nil]
      when 'true' then [true, true]
      when 'false' then [true, false]
      else [false, nil]
      end
    when :string_literal
      parts = n[1][1..] || []
      return [false, nil] unless parts.all? { |p| p.is_a?(Array) && p[0] == :@tstring_content }

      [true, parts.map { |p| p[1] }.join]
    when :unary
      ok, v = lit(n[2])
      ok && v.is_a?(Numeric) && n[1] == :-@ ? [true, -v] : [false, nil]
    when :array
      return [true, []] if n[1].nil?

      items = n[1].map { |x| lit(x) }
      items.all?(&:first) ? [true, items.map(&:last)] : [false, nil]
    when :hash then n[1].nil? ? [true, {}] : [false, nil]
    else [false, nil]
    end
  end

  def walk(node, &blk)
    return unless node.is_a?(Array)

    blk.call(node)
    node.each { |c| walk(c, &blk) if c.is_a?(Array) }
  end

  def const_name(n)
    return nil unless n.is_a?(Array)

    case n[0]
    when :var_ref, :const_ref then n[1][0] == :@const ? n[1][1] : nil
    when :const_path_ref
      left = const_name(n[1])
      left && n[2][0] == :@const ? "#{left}::#{n[2][1]}" : nil
    when :top_const_ref then n[1][1]
    when :call, :method_add_arg then const_name(n[1])
    end
  end

  def first_arg(args)
    args = args[1] if args.is_a?(Array) && args[0] == :arg_paren
    return nil unless args.is_a?(Array)

    if args[0] == :args_add_block
      list = args[1]
      list = list[1] if list.is_a?(Array) && list[0] == :args_add_star
      return list.is_a?(Array) ? list[0] : nil
    end
    nil
  end

  def raise_sites(body)
    sites = []
    walk(body) do |n|
      args = nil
      ident = nil
      if n[0] == :command && n[1].is_a?(Array) && n[1][0] == :@ident && n[1][1] == 'raise'
        ident = n[1]
        args = n[2]
      elsif n[0] == :method_add_arg && n[1].is_a?(Array) && n[1][0] == :fcall && n[1][1][1] == 'raise'
        ident = n[1][1]
        args = n[2]
      end
      next unless ident

      arg = first_arg(args)
      type = const_name(arg)
      type ||= 'RuntimeError' if arg.is_a?(Array) && arg[0] == :string_literal
      sites << { 'type' => type, 'line' => ident[2][0] } if type
    end
    sites
  end

  def param(name, tags, optional, hint = nil, default = nil)
    { 'name' => name, 'hint' => hint || hint_of_type(tags[name]), 'native' => tags[name].to_s,
      'optional' => optional, 'default' => default, 'out' => false }
  end

  def kept_reason(params, rest, kw, kwrest, blk, body)
    reason = nil
    reason = 'takes *args' if rest
    reason ||= 'takes keyword arguments' if kw || kwrest
    reason ||= 'takes a block (&blk)' if blk
    yields = false
    envs = false
    globals = false
    walk(body) do |n|
      yields = true if %i[yield yield0].include?(n[0])
      envs = true if n[0] == :var_ref && n[1].is_a?(Array) && n[1][0] == :@const && n[1][1] == 'ENV'
      globals = true if n[0] == :var_field && n[1].is_a?(Array) && n[1][0] == :@gvar
    end
    reason ||= 'yields to a block' if yields
    reason ||= 'writes a global variable' if globals
    reason ||= 'reads the environment (ENV)' if envs
    if reason.nil?
      cb = params.find { |p| p['hint'] == 'function' || p['name'].match?(CALLBACK_NAME) }
      reason = "takes a callback (#{cb['name']})" if cb
    end
    reason
  end

  def param_var(node, names)
    return nil unless node.is_a?(Array) && node[0] == :var_ref && node[1][0] == :@ident && names.include?(node[1][1])

    node[1][1]
  end

  def body_facts(body, names)
    mutates = []
    prints = false
    walk(body) do |n|
      case n[0]
      when :command, :fcall, :vcall
        id = n[1]
        prints = true if id.is_a?(Array) && id[0] == :@ident && PRINTERS.include?(id[1])
      when :call
        v = param_var(n[1], names)
        mutates << v if v && n[3].is_a?(Array) && MUTATORS.include?(n[3][1])
      when :binary
        v = param_var(n[1], names)
        mutates << v if v && n[2] == :<<
      when :aref_field
        v = param_var(n[1], names)
        mutates << v if v
      end
    end
    [mutates.uniq.sort, prints]
  end

  def analyze_def(node, lines)
    name = node[1][1]
    line = node[1][2][0]
    plist = node[2]
    plist = plist[1] if plist.is_a?(Array) && plist[0] == :paren
    plist = nil unless plist.is_a?(Array) && plist[0] == :params
    req, opt, rest, post, kw, kwrest, blk = plist ? plist[1..7] : [nil] * 7
    tags, ret_tag = yard_tags(lines, line)
    params = []
    (req || []).each { |p| params << param(p[1], tags, false) if p[0] == :@ident }
    (opt || []).each do |p, dflt|
      ok, v = lit(dflt)
      hint = hint_of_type(tags[p[1]])
      hint = literal_hint(v) if hint == 'any' && ok
      params << param(p[1], tags, true, hint, ok ? JSON.parse(encode(v)) : nil)
    end
    (post || []).each { |p| params << param(p[1], tags, false) if p[0] == :@ident }
    body = node[3]
    reason = kept_reason(params, rest, kw, kwrest, blk, body)
    return [nil, { 'name' => name, 'reason' => reason }] if reason

    mutates, prints = body_facts(body, params.map { |p| p['name'] })
    throws = raise_sites(body).sort_by { |t| [t['line'], t['type']] }
    [{ 'name' => name, 'owner' => '', 'file' => nil, 'line' => line, 'params' => params,
       'returns_hint' => hint_of_type(ret_tag), 'throws' => throws, 'mutates' => mutates, 'prints' => prints,
       'async' => false }, nil]
  end

  def discover(unit, repo)
    source = strip_block(File.read(unit, encoding: 'UTF-8'))
    sexp = Ripper.sexp(source)
    raise "syntax error in #{unit}" if sexp.nil?

    rel = rel_of(unit, repo)
    lines = source.lines
    exports = []
    kept = []
    walk_body(sexp[1], '', lines, rel, exports, kept)
    { 'module_kind' => 'rb', 'exports' => exports, 'kept' => kept.sort_by { |k| k['name'] } }
  end

  # walk_body collects what a body of statements offers. owner is "" at the top
  # level and the qualified constant inside module and class bodies, where only
  # singleton methods count: def self.x, defs inside class << self, and methods
  # that module_function (bare or with names) turns into module methods.
  def walk_body(stmts, owner, lines, rel, exports, kept)
    stmts = stmts.is_a?(Array) && stmts[0] == :bodystmt ? stmts[1] : stmts
    return unless stmts.is_a?(Array)

    module_function_all = false
    module_function_names = module_function_names_in(stmts)
    private_from_here = false
    stmts.each do |st|
      next unless st.is_a?(Array)

      case st[0]
      when :var_ref, :vcall
        word = st[1].is_a?(Array) ? st[1][1] : nil
        module_function_all = true if word == 'module_function'
        private_from_here = true if %w[private protected].include?(word)
      when :def
        name = st[1][1]
        next if name.start_with?('_') || private_from_here
        next unless owner.empty? || module_function_all || module_function_names.include?(name)

        add_export(st, owner, lines, rel, exports, kept)
      when :defs
        next if st[3][1].start_with?('_') || private_from_here || !(st[1][0] == :var_ref && st[1][1][1] == 'self')

        add_export([:def, st[3], st[4], st[5]], owner, lines, rel, exports, kept)
      when :sclass
        walk_singleton(st[2], owner, lines, rel, exports, kept) if st[1][0] == :var_ref && st[1][1][1] == 'self' && !owner.empty?
      when :class, :module
        n = const_name(st[1])
        next unless n && !n.start_with?('_')

        full = owner.empty? ? n : "#{owner}::#{n}"
        before = exports.length
        walk_body(st[st[0] == :class ? 3 : 2], full, lines, rel, exports, kept)
        kept << { 'name' => full, 'reason' => 'class or module export: only singleton and module_function methods are supported' } if exports.length == before
      end
    end
  end

  def walk_singleton(body, owner, lines, rel, exports, kept)
    stmts = body.is_a?(Array) && body[0] == :bodystmt ? body[1] : body
    return unless stmts.is_a?(Array)

    private_from_here = false
    stmts.each do |st|
      next unless st.is_a?(Array)

      if %i[var_ref vcall].include?(st[0]) && %w[private protected].include?(st[1].is_a?(Array) ? st[1][1] : nil)
        private_from_here = true
      elsif st[0] == :def && !st[1][1].start_with?('_') && !private_from_here
        add_export(st, owner, lines, rel, exports, kept)
      end
    end
  end

  def module_function_names_in(stmts)
    names = []
    stmts.each do |st|
      next unless st.is_a?(Array) && st[0] == :command && st[1].is_a?(Array) && st[1][1] == 'module_function'

      args = st[2]
      args = args[1] if args.is_a?(Array) && args[0] == :args_add_block
      (args || []).each do |a|
        names << a[1][1][1] if a.is_a?(Array) && a[0] == :symbol_literal && a[1].is_a?(Array) && a[1][1].is_a?(Array)
      end
    end
    names
  end

  def add_export(node, owner, lines, rel, exports, kept)
    e, k = analyze_def(node, lines)
    if e
      e['file'] = rel
      e['owner'] = owner
      exports << e
    else
      k['name'] = "#{owner}.#{k['name']}" unless owner.empty?
      kept << k
    end
  end

  # ---------- scan ----------
  STDLIB = %w[json set time date securerandom digest base64 stringio strscan erb yaml csv uri net/http open3 fileutils
              tempfile pathname optparse logger forwardable ostruct benchmark bigdecimal rational complex timeout shellwords
              English observer singleton delegate comparable enumerator zlib socket openssl ripper pp prettyprint].freeze
  RISKS = {
    'filesystem' => /\b(File|Dir|FileUtils|IO|Tempfile|Pathname)\./,
    'network' => /Net::HTTP|\bSocket\b|open-uri|TCPSocket|URI\.open/,
    'subprocess' => /\bsystem\(|`|Open3|\bspawn\(|\bexec\(|%x\(/,
    'randomness' => /\b(rand|srand|Random|SecureRandom|shuffle|sample)\b/,
    'clock' => /Time\.now|Date\.today|Process\.clock_gettime|DateTime\.now/,
    'reads ARGV' => /\bARGV\b/,
    'writes to stdout' => /^\s*(puts|print|pp|printf)\b|\$stdout\.(puts|print|write)/
  }.freeze

  def resolve_local(repo, from_dir, name, relative)
    base = name.end_with?('.rb') ? name : "#{name}.rb"
    cands = relative ? [File.expand_path(base, from_dir)] : [File.join(repo, base), File.join(repo, 'lib', base)]
    cands.each { |c| return rel_of(c, repo) if File.file?(c) && c.start_with?(repo) }
    nil
  end

  def scan_one(repo, rel)
    path = File.join(repo, rel)
    source = strip_block(File.read(path, encoding: 'UTF-8'))
    local = Set.new
    external = Set.new
    source.each_line do |l|
      if l =~ /^\s*require_relative\s+['"]([^'"]+)['"]/
        hit = resolve_local(repo, File.dirname(path), Regexp.last_match(1), true)
        local << hit if hit && hit != rel
      elsif l =~ /^\s*require\s+['"]([^'"]+)['"]/
        name = Regexp.last_match(1)
        hit = resolve_local(repo, File.dirname(path), name, false)
        if hit
          local << hit unless hit == rel
        elsif !STDLIB.include?(name) && !STDLIB.include?(name.split('/').first)
          external << name.split('/').first
        end
      end
    end
    risks = RISKS.select { |_, re| source.match?(re) }.keys
    env_reads = source.scan(/\bENV\b/).length
    risks << 'environment' if env_reads.positive?
    regex = source.match?(%r{=~|!~|\bRegexp\b|\.(?:match\??|scan|gsub!?|sub!?|slice|index|split)\(?\s*/})
    { 'unit' => rel, 'size' => source.length, 'lines' => source.count("\n") + 1,
      'imports' => { 'local' => local.to_a.sort, 'external' => external.to_a.sort },
      'regex' => regex, 'env_reads' => env_reads, 'risks' => risks.sort }
  end

  # ---------- execution ----------
  def load_unit(unit, repo)
    $LOAD_PATH.unshift(repo) unless $LOAD_PATH.include?(repo)
    real = $stdout
    $stdout = $stderr
    begin
      load unit
    ensure
      $stdout = real
    end
    declared = discover(unit, repo)['exports'].map { |e| e['owner'].to_s.empty? ? e['name'] : "#{e['owner']}.#{e['name']}" }
    @names = declared.select { |n| callable?(n) }
  end

  # target returns the object a call of full name "Owner.method" or "method" goes to, and the method name.
  def target(full)
    owner, _, meth = full.rpartition('.')
    return [TOPLEVEL_BINDING.receiver, meth] if owner.empty?

    [Object.const_get(owner), meth]
  rescue NameError
    [nil, meth]
  end

  def callable?(full)
    obj, meth = target(full)
    return false if obj.nil?

    obj.equal?(TOPLEVEL_BINDING.receiver) ? (Object.private_method_defined?(meth) || Object.method_defined?(meth)) : obj.respond_to?(meth)
  end

  def names
    @names || []
  end

  def err_info(e)
    msg = e.message.to_s.dup
    msg = msg.encode('UTF-8', invalid: :replace, undef: :replace) unless msg.encoding == Encoding::UTF_8 && msg.valid_encoding?
    [class_name(e), msg]
  end

  def execute(name, raw_args)
    raise Drop, "#{name} is not an exported function" unless names.include?(name) && !name.split('.').last.start_with?('_')

    args = raw_args.map { |a| decode(a) }
    main, meth = target(name)
    buf = StringIO.new
    old = $stdout
    $stdout = buf
    thrown = nil
    result = nil
    begin
      result = Timeout.timeout(call_timeout, CallTimeout) { main.send(meth.to_sym, *args) }
    rescue CallTimeout
      raise Drop, "the call did not finish in #{call_timeout}s (GO_ANYTHING_CALL_TIMEOUT)"
    rescue SignalException, NoMemoryError => e
      raise e
    rescue Exception => e # rubocop:disable Lint/RescueException -- the original's exception is the recorded outcome
      thrown = e
    ensure
      $stdout = old
    end
    after = begin
      args.map { |a| encode(a) }
    rescue Unencodable => e
      raise Drop, "arguments after the call: #{e.message}"
    end
    res = outcome_json(thrown, result)
    out = buf.string.dup.force_encoding('UTF-8')
    raise Drop, 'stdout is not valid UTF-8' unless out.valid_encoding?

    [res, after, out]
  end

  def outcome_json(thrown, result)
    if thrown
      type, msg = err_info(thrown)
      %({"err":{"type":#{enc_str(type)},"message":#{enc_str(msg)}}})
    else
      %({"ok":#{encode(result)}})
    end
  rescue Unencodable => e
    raise Drop, "result: #{e.message}"
  end

  def cmd_record(unit, repo, in_file, out_file)
    load_unit(unit, repo)
    lines = []
    File.foreach(in_file, encoding: 'UTF-8') do |l|
      next if l.strip.empty?

      req = JSON.parse(l)
      begin
        res, after, out = execute(req['fn'], req['args'])
        lines << %({"result":#{res},"args_after":[#{after.join(',')}],"stdout":#{enc_str(out)}})
      rescue Drop => e
        lines << %({"drop":#{enc_str(e.message)}})
      end
    end
    File.write(out_file, lines.map { |l| "#{l}\n" }.join)
  end

  def write(s)
    REAL_OUT.write("#{s}\n")
  end

  def cmd_serve(unit, repo)
    load_unit(unit, repo)
    $stdin.each_line do |line|
      next if line.strip.empty?

      begin
        req = JSON.parse(line)
      rescue JSON::ParserError => e
        write(%({"id":null,"result":{"err":{"type":"BadRequest","message":#{enc_str(e.message)}}},"panic":"","args_after":[],"stdout":""}))
        next
      end
      id = JSON.generate(req['id'])
      if req['fn'] == '__exports'
        write(%({"id":#{id},"result":{"ok":#{encode(names.sort)}},"panic":"","args_after":[],"stdout":""}))
        next
      end
      begin
        res, after, out = execute(req['fn'], req['args'] || [])
        write(%({"id":#{id},"result":#{res},"panic":"","args_after":[#{after.join(',')}],"stdout":#{enc_str(out)}}))
      rescue Drop => e
        write(%({"id":#{id},"result":{"err":{"type":"Unencodable","message":#{enc_str(e.message)}}},"panic":"","args_after":[],"stdout":""}))
      end
    end
  end

  def time_calls(calls, run)
    sets = calls.map { |_, a| a.map { |x| decode(x) } }
    old = $stdout
    $stdout = StringIO.new
    begin
      t0 = Process.clock_gettime(Process::CLOCK_MONOTONIC, :nanosecond)
      calls.each_with_index do |(fn, _), i|
        begin
          run.call(fn, sets[i])
        rescue Exception # rubocop:disable Lint/RescueException -- an error is an outcome too
          nil
        end
      end
      Process.clock_gettime(Process::CLOCK_MONOTONIC, :nanosecond) - t0
    ensure
      $stdout = old
    end
  end

  def cmd_bench(unit, repo, cases_file, shim_path, passes)
    load_unit(unit, repo)
    load shim_path
    main = TOPLEVEL_BINDING.receiver
    calls = []
    File.foreach(cases_file, encoding: 'UTF-8') do |l|
      next if l.strip.empty?

      c = JSON.parse(l)
      calls << [c['fn'], c['args']] if names.include?(c['fn']) && !c['fn'].start_with?('_')
    end
    original = ->(fn, args) { main.send(fn.to_sym, *args) }
    via_shim = ->(fn, args) { GoAnything.call_go(fn, args) }
    time_calls(calls, original)
    time_calls(calls, via_shim)
    a = 0
    b = 0
    passes.times do
      a += time_calls(calls, original)
      b += time_calls(calls, via_shim)
    end
    write(JSON.generate('calls' => calls.length, 'passes' => passes, 'original_ns' => a, 'shim_ns' => b))
  end

  def scan_all(repo)
    $stdin.read.split("\n").map(&:strip).reject(&:empty?).map do |rel|
      entry = { 'unit' => rel, 'error' => '', 'exports' => [], 'kept' => [], 'module_kind' => '',
                'imports' => { 'local' => [], 'external' => [] }, 'risks' => [] }
      begin
        entry.merge!(scan_one(repo, rel))
        entry.merge!(discover(File.join(repo, rel), repo))
      rescue StandardError, SyntaxError => e
        entry['error'] = "#{e.class}: #{e.message}".lines.first.to_s.strip
      end
      entry
    end
  end

  def main(argv)
    cmd, *args = argv
    if cmd.nil?
      warn 'usage: driver.rb exports|record|serve|bench|scan ...'
      return 2
    end
    repo = File.expand_path(ENV['GO_ANYTHING_REPO'] || (cmd == 'exports' && args[1]) || Dir.pwd)
    case cmd
    when 'exports'
      write(JSON.generate(discover(File.expand_path(args[0]), File.expand_path(args[1] || repo))))
    when 'record' then cmd_record(File.expand_path(args[0]), repo, args[1], args[2])
    when 'serve' then cmd_serve(File.expand_path(args[0]), repo)
    when 'bench' then cmd_bench(File.expand_path(args[0]), repo, args[1], File.expand_path(args[2]), [(args[3] || 3).to_i, 1].max)
    when 'scan' then write(JSON.generate(scan_all(File.expand_path(args[0]))))
    else
      warn "unknown subcommand #{cmd}"
      return 2
    end
    0
  end
end

# capture.rb loads this file for its codec and must not start a command.
exit(GoAnythingDriver.main(ARGV)) unless ENV['GO_ANYTHING_CAPTURE_CHILD'] == '1'
