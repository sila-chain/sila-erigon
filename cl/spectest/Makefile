.PHONY: clean setup example run clean

tests:
	$(MAKE) -C ../.. test-fixtures-cl

clean:
	rm -rf ../../test-fixtures-cache/cl_sila-mainnet

sila-mainnet:
	CGO_CFLAGS=-D__BLST_PORTABLE__ go test -run=/sila-mainnet/ -v --timeout 30m

whisk:
	CGO_CFLAGS=-D__BLST_PORTABLE__ go test -run=/sila-mainnet/whisk/ -v --timeout 30m

sip7594:
	CGO_CFLAGS=-D__BLST_PORTABLE__ go test -run=/sila-mainnet/sip7594/ -v --timeout 30m

capella:
	CGO_CFLAGS=-D__BLST_PORTABLE__ go test -run=/sila-mainnet/capella/ -v --timeout 30m

deneb:
	CGO_CFLAGS=-D__BLST_PORTABLE__ go test -run=/sila-mainnet/deneb/ -v --timeout 30m

electra:
	CGO_CFLAGS=-D__BLST_PORTABLE__ go test -run=/sila-mainnet/electra/ -v --timeout 30m

fulu:
	CGO_CFLAGS=-D__BLST_PORTABLE__ go test -tags=spectest -run=/sila-mainnet/fulu/ -v --timeout 30m

gloas:
	CGO_CFLAGS=-D__BLST_PORTABLE__ go test -tags=spectest -run=/sila-mainnet/gloas/ -v --timeout 30m
