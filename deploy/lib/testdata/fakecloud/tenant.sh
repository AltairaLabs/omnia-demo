#!/usr/bin/env bash
# A fake cloud's tenant step, for deploy/lib's tests: it logs its call to
# $FAKE_LOG and does nothing else.
echo "tenant.sh $*" >>"$FAKE_LOG"
