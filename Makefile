.PHONY: demo test typecheck clean

demo:
	npm run demo

test:
	npm test

typecheck:
	npm run typecheck

clean:
	rm -rf .demo-state dist
