swagger:
	scripts/swagger.sh

tidy:
	scripts/tidy.sh

check_license:
	scripts/license.sh

check_brand:
	python3 -m unittest scripts/check_brand_name_test.py
	python3 scripts/check_brand_name.py

check_logging:
	python3 -m unittest scripts/check_logging_policy_test.py
	python3 scripts/check_logging_policy.py --baseline scripts/logging_baseline.json

check_i18n: check_brand
	python3 -m unittest scripts/check_i18n_policy_test.py
	python3 -m unittest scripts/check_copy_conventions_test.py
	python3 scripts/check_i18n_policy.py --baseline scripts/i18n_baseline.json
	python3 scripts/check_copy_conventions.py

check_comments:
	python3 -m unittest scripts/check_no_plain_comments_test.py
	python3 scripts/check_no_plain_comments.py --working-tree

check_skill_mirrors:
	python3 -m unittest scripts/check_skill_mirror_consistency_test.py
	python3 scripts/check_skill_mirror_consistency.py

add_apache_license:
	python3 scripts/add_apache_license.py --git-added --staged

proto:
	scripts/proto.sh

pre_commit: tidy swagger check_license check_brand check_i18n check_logging check_comments check_skill_mirrors

DOCKER_PLATFORMS ?=
DOCKER_IMAGES ?= backend,frontend,all-in-one
DOCKER_TAG ?= local
DOCKER_BUILD_ARGS = $(if $(DOCKER_PLATFORMS),--platforms $(DOCKER_PLATFORMS)) --images $(DOCKER_IMAGES) --tag $(DOCKER_TAG)

docker-images:
	scripts/docker-build-images.sh $(DOCKER_BUILD_ARGS) --verify

docker-images-from-dist:
	scripts/docker-build-images.sh $(DOCKER_BUILD_ARGS) --skip-package --verify

docker-smoke:
	scripts/docker-build-images.sh $(DOCKER_BUILD_ARGS) --skip-package --verify --smoke

.PHONY: check_brand check_comments check_i18n check_license check_logging check_skill_mirrors docker-images docker-images-from-dist docker-smoke
