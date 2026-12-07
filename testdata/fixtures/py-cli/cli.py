"""A small command-line program used as a go-anything whole-app fixture."""

import argparse
import os
import sys

import textkit


def build_parser():
    parser = argparse.ArgumentParser(prog="cli.py")
    sub = parser.add_subparsers(dest="command", required=True)
    p = sub.add_parser("slug")
    p.add_argument("text")
    p = sub.add_parser("shout")
    p.add_argument("text")
    p.add_argument("--twice", action="store_true")
    p = sub.add_parser("count")
    p.add_argument("path")
    p = sub.add_parser("note")
    p.add_argument("name")
    p.add_argument("text")
    p = sub.add_parser("hello")
    p.add_argument("name")
    return parser


def main(argv):
    args = build_parser().parse_args(argv)
    if args.command == "slug":
        print(textkit.slugify(args.text))
    elif args.command == "shout":
        line = textkit.shout(args.text)
        print(line)
        if args.twice:
            print(line)
    elif args.command == "count":
        try:
            with open(args.path, encoding="utf-8") as handle:
                print(len(handle.read().splitlines()))
        except FileNotFoundError:
            print("error: no such file: " + args.path, file=sys.stderr)
            sys.exit(2)
    elif args.command == "note":
        os.makedirs("notes", exist_ok=True)
        with open(os.path.join("notes", args.name + ".txt"), "w", encoding="utf-8") as handle:
            handle.write(args.text + "\n")
        print("saved " + args.name)
    elif args.command == "hello":
        print(os.environ.get("GREETING", "Hello") + ", " + args.name + "!")


if __name__ == "__main__":
    main(sys.argv[1:])
