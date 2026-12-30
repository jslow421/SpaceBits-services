all: go

.PHONY: all go go-launches go-explorer go-feeds go-iss go-space-weather go-launch-results go-launch-schedule

GO_LAMBDA_BUILD = CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -tags lambda.norpc -ldflags "-s -w"

go: go-launches go-explorer go-feeds go-iss go-space-weather go-launch-results go-launch-schedule

go-launches:
	$(GO_LAMBDA_BUILD) -o ../spacecloud/out/collect_launches/bootstrap ./collectNextRocketLaunches

go-explorer:
	$(GO_LAMBDA_BUILD) -o out/collectdeepspace/bootstrap ./collectdeepspace
	$(GO_LAMBDA_BUILD) -o out/readdeepspace/bootstrap ./readdeepspace

go-iss:
	$(GO_LAMBDA_BUILD) -o out/collectiss/bootstrap ./collectiss
	$(GO_LAMBDA_BUILD) -o out/readiss/bootstrap ./readiss

go-space-weather:
	$(GO_LAMBDA_BUILD) -o out/collectspaceweather/bootstrap ./collectspaceweather
	$(GO_LAMBDA_BUILD) -o out/readspaceweather/bootstrap ./readspaceweather

go-launch-results:
	$(GO_LAMBDA_BUILD) -o out/collectlaunchresults/bootstrap ./collectlaunchresults
	$(GO_LAMBDA_BUILD) -o out/readlaunchresults/bootstrap ./readlaunchresults

go-launch-schedule:
	$(GO_LAMBDA_BUILD) -o out/collectlaunchschedule/bootstrap ./collectlaunchschedule
	$(GO_LAMBDA_BUILD) -o out/readlaunchschedule/bootstrap ./readlaunchschedule

go-feeds:
	$(GO_LAMBDA_BUILD) -o out/readupcominglaunches/bootstrap ./readupcominglaunches
	$(GO_LAMBDA_BUILD) -o out/retrievenearearthobjects/bootstrap ./retrievenearearthobjects
	$(GO_LAMBDA_BUILD) -o out/readnearearthobjects/bootstrap ./collectandstorenearearthobjects
	$(GO_LAMBDA_BUILD) -o out/readpeople/bootstrap ./readpeople
	$(GO_LAMBDA_BUILD) -o out/getpeopleinspacedata/bootstrap ./getpeopleinspacedata
