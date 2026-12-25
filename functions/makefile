all:
	+$(MAKE) -C ./collectandstorenearearthobjects
	+$(MAKE) -C ./readpeople
	+$(MAKE) -C ./retrievenearearthobjects
	+$(MAKE) -C ./getpeopleinspacedata
	+$(MAKE) -C ./readupcominglaunches

.PHONY: all go go-launches go-explorer

GO_LAMBDA_BUILD = CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -tags lambda.norpc -ldflags "-s -w"

go: go-launches go-explorer

go-launches:
	$(GO_LAMBDA_BUILD) -o ../spacecloud/out/collect_launches/bootstrap ./collectNextRocketLaunches

go-explorer:
	$(GO_LAMBDA_BUILD) -o out/collectdeepspace/bootstrap ./collectdeepspace
	$(GO_LAMBDA_BUILD) -o out/readdeepspace/bootstrap ./readdeepspace
