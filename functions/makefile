all: go

.PHONY: all go go-launches go-explorer go-feeds

GO_LAMBDA_BUILD = CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -tags lambda.norpc -ldflags "-s -w"

go: go-launches go-explorer go-feeds

go-launches:
	$(GO_LAMBDA_BUILD) -o ../spacecloud/out/collect_launches/bootstrap ./collectNextRocketLaunches

go-explorer:
	$(GO_LAMBDA_BUILD) -o out/collectdeepspace/bootstrap ./collectdeepspace
	$(GO_LAMBDA_BUILD) -o out/readdeepspace/bootstrap ./readdeepspace

go-feeds:
	$(GO_LAMBDA_BUILD) -o out/readupcominglaunches/bootstrap ./readupcominglaunches
	$(GO_LAMBDA_BUILD) -o out/retrievenearearthobjects/bootstrap ./retrievenearearthobjects
	$(GO_LAMBDA_BUILD) -o out/readnearearthobjects/bootstrap ./collectandstorenearearthobjects
	$(GO_LAMBDA_BUILD) -o out/readpeople/bootstrap ./readpeople
	$(GO_LAMBDA_BUILD) -o out/getpeopleinspacedata/bootstrap ./getpeopleinspacedata
