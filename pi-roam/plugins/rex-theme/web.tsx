import { defineFacet } from "@earendil-works/pi-roam/v1";
import { pageHold } from "@earendil-works/pi-roam/v1/web";
import { useLayoutEffect } from "react";
import styles from "./theme.module.css";

function RexTheme() {
	useLayoutEffect(() => {
		const root = document.documentElement;
		root.classList.add(styles.rex);
		return () => root.classList.remove(styles.rex);
	}, []);
	return null;
}

export default defineFacet((_host, self) => pageHold(self, RexTheme));
