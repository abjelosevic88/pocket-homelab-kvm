#!/usr/bin/env python3
"""Replace V4L2 with a paced synthetic input while preserving the encoder args."""
import os
import sys

args = sys.argv[1:]
args = args[args.index("-vf"):]
os.execvp("ffmpeg", ["ffmpeg", "-nostdin", "-loglevel", "error", "-re", "-f", "lavfi",
                     "-i", "testsrc2=size=1268x720:rate=30,pad=1280:720:6:0:black", *args])
