VERSION ?= dev
IMAGE   ?= pulse:local

.PHONY: test run build docker kind-up deploy smoke clean

test:            ## vet + tests with the race detector
	go vet ./...
	go test -race ./...

build:
	go build -ldflags "-X main.version=$(VERSION)" -o bin/pulse ./cmd/pulse

run: build       ## run locally with the example config
	./bin/pulse -config config.example.json

docker:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

kind-up:         ## local Kubernetes cluster with the image loaded
	kind create cluster --name pulse
	docker build -t pulse:ci .
	kind load docker-image pulse:ci --name pulse

deploy:
	kubectl apply -k deploy/k8s/overlays/kind
	kubectl -n pulse rollout status deployment/pulse

smoke:
	kubectl -n pulse port-forward service/pulse 8080:80

clean:
	rm -rf bin coverage.out
